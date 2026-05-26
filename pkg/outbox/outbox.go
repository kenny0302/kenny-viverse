// Package outbox implements the transactional-outbox relay used by every
// Plaza service that emits domain events. The pattern:
//
//  1. Service inserts the row into its own table AND inserts a row into
//     `outbox` in the same SQL transaction — both committed atomically.
//  2. A background Relay goroutine pulls pending rows, publishes them to
//     NATS, and marks them published.
//
// This guarantees at-least-once delivery without distributed transactions.
// Consumers must be idempotent (use the event_id ULID).
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"
)

// Row is the in-DB representation of a pending outbox event.
type Row struct {
	ID         int64
	EventType  string
	Payload    json.RawMessage
	Attempts   int32
	NextRetry  time.Time
	CreatedAt  time.Time
}

// Relay polls outbox table and publishes to JetStream.
type Relay struct {
	pool       *pgxpool.Pool
	js         jetstream.JetStream
	log        *zap.Logger
	pollEvery  time.Duration
	batchSize  int32
	maxAttempt int32
}

type Option func(*Relay)

func WithPollInterval(d time.Duration) Option { return func(r *Relay) { r.pollEvery = d } }
func WithBatchSize(n int32) Option            { return func(r *Relay) { r.batchSize = n } }
func WithMaxAttempts(n int32) Option          { return func(r *Relay) { r.maxAttempt = n } }

func NewRelay(pool *pgxpool.Pool, js jetstream.JetStream, log *zap.Logger, opts ...Option) *Relay {
	r := &Relay{
		pool:       pool,
		js:         js,
		log:        log,
		pollEvery:  500 * time.Millisecond,
		batchSize:  100,
		maxAttempt: 10,
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Enqueue inserts an outbox row inside a caller-provided transaction.
// The CALLER must own the tx (so the domain write + the outbox write commit
// together). Returns the assigned outbox row id.
func Enqueue(ctx context.Context, tx pgx.Tx, eventType string, payload any) (int64, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("marshal payload: %w", err)
	}
	var id int64
	err = tx.QueryRow(ctx, `
		INSERT INTO outbox (event_type, payload, status, attempts, next_retry_at)
		VALUES ($1, $2, 'pending', 0, now())
		RETURNING id`,
		eventType, body,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert outbox: %w", err)
	}
	return id, nil
}

// Run blocks until ctx is canceled. Drives the polling loop.
func (r *Relay) Run(ctx context.Context) error {
	t := time.NewTicker(r.pollEvery)
	defer t.Stop()
	r.log.Info("outbox relay started",
		zap.Duration("poll_every", r.pollEvery),
		zap.Int32("batch", r.batchSize),
	)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if err := r.drainOnce(ctx); err != nil && !errors.Is(err, context.Canceled) {
				r.log.Error("outbox drain", zap.Error(err))
			}
		}
	}
}

func (r *Relay) drainOnce(ctx context.Context) error {
	// SKIP LOCKED so multiple relay replicas can run side-by-side without
	// each row being claimed twice.
	rows, err := r.pool.Query(ctx, `
		SELECT id, event_type, payload, attempts
		  FROM outbox
		 WHERE status = 'pending' AND next_retry_at <= now()
		 ORDER BY id
		 LIMIT $1
		 FOR UPDATE SKIP LOCKED`,
		r.batchSize,
	)
	if err != nil {
		return fmt.Errorf("select pending: %w", err)
	}
	type pending struct {
		ID        int64
		EventType string
		Payload   []byte
		Attempts  int32
	}
	var batch []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.ID, &p.EventType, &p.Payload, &p.Attempts); err != nil {
			rows.Close()
			return fmt.Errorf("scan: %w", err)
		}
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iter: %w", err)
	}
	if len(batch) == 0 {
		return nil
	}

	for _, p := range batch {
		subject := p.EventType
		ack, err := r.js.Publish(ctx, subject, p.Payload,
			jetstream.WithMsgID(fmt.Sprintf("outbox-%d", p.ID)),
		)
		if err != nil {
			r.markFailed(ctx, p.ID, p.Attempts+1, err.Error())
			continue
		}
		_ = ack
		if _, err := r.pool.Exec(ctx, `
			UPDATE outbox
			   SET status='published', published_at=now()
			 WHERE id=$1`, p.ID); err != nil {
			r.log.Error("mark published", zap.Int64("id", p.ID), zap.Error(err))
		}
	}
	return nil
}

func (r *Relay) markFailed(ctx context.Context, id int64, attempts int32, msg string) {
	// Exponential backoff: 1s, 2s, 4s, 8s ... capped at 5min.
	delay := time.Duration(math.Min(math.Pow(2, float64(attempts)), 300)) * time.Second
	status := "pending"
	if attempts >= r.maxAttempt {
		status = "failed"
	}
	if _, err := r.pool.Exec(ctx, `
		UPDATE outbox
		   SET status=$2,
		       attempts=$3,
		       next_retry_at=now() + $4::interval,
		       last_error=$5
		 WHERE id=$1`,
		id, status, attempts, fmt.Sprintf("%d seconds", int(delay.Seconds())), msg,
	); err != nil {
		r.log.Error("mark failed", zap.Int64("id", id), zap.Error(err))
	}
}
