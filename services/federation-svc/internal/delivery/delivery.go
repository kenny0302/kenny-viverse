// Package delivery is the outbound side of federation. Two pieces:
//
//   - Enqueuer: triggered by NATS post.created.v1 / social.followed.v1 etc.
//     Builds the AS2 Activity, signs it (per-actor RSA key), and inserts one
//     federation_deliveries row per target inbox (de-duplicating on sharedInbox).
//
//   - Worker: a fleet of N goroutines that claim pending rows via
//     SKIP LOCKED, POST them, and update status with exponential backoff.
package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"

	"go.uber.org/zap"

	"github.com/kenny0302/plaza/pkg/apub"
	"github.com/kenny0302/plaza/pkg/httpsig"
	"github.com/kenny0302/plaza/services/federation-svc/internal/repo"
)

type Worker struct {
	repo        *repo.Repo
	client      *http.Client
	userAgent   string
	maxAttempts int32
	pollEvery   time.Duration
	timeout     time.Duration
	log         *zap.Logger
}

func NewWorker(r *repo.Repo, userAgent string, maxAttempts int32, pollEvery, timeout time.Duration, log *zap.Logger) *Worker {
	return &Worker{
		repo:        r,
		client:      &http.Client{Timeout: timeout},
		userAgent:   userAgent,
		maxAttempts: maxAttempts,
		pollEvery:   pollEvery,
		timeout:     timeout,
		log:         log,
	}
}

func (w *Worker) Run(ctx context.Context, parallel int) error {
	t := time.NewTicker(w.pollEvery)
	defer t.Stop()
	sem := make(chan struct{}, parallel)
	w.log.Info("delivery worker started",
		zap.Int("parallel", parallel),
		zap.Int32("max_attempts", w.maxAttempts),
	)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		batch, err := w.repo.ClaimNextDeliveries(ctx, 50)
		if err != nil {
			w.log.Error("claim", zap.Error(err))
			continue
		}
		for _, d := range batch {
			d := d
			sem <- struct{}{}
			go func() {
				defer func() { <-sem }()
				w.deliver(ctx, d)
			}()
		}
	}
}

func (w *Worker) deliver(ctx context.Context, d repo.Delivery) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TargetInbox, bytes.NewReader(d.Body))
	if err != nil {
		_ = w.repo.MarkFailed(ctx, d.ID, 0, err.Error(), w.maxAttempts, backoff(d.Attempts))
		return
	}
	req.Header.Set("Content-Type", apub.ContentTypeAS)
	req.Header.Set("User-Agent", w.userAgent)

	// The signing key is the actor's private key. We look it up by actor URI
	// → local account row → private_key_pem. The keyId is actorURI + "#main-key".
	actor, err := w.repo.FindLocalActorByUsername(ctx, usernameFromURI(d.ActorURI))
	if err != nil {
		_ = w.repo.MarkFailed(ctx, d.ID, 0, fmt.Sprintf("find actor: %v", err), w.maxAttempts, backoff(d.Attempts))
		return
	}
	priv, err := httpsig.ParsePrivateKey(actor.PrivateKeyPEM)
	if err != nil {
		_ = w.repo.MarkFailed(ctx, d.ID, 0, fmt.Sprintf("parse priv: %v", err), w.maxAttempts, backoff(d.Attempts))
		return
	}
	if err := httpsig.Sign(req, d.ActorURI+"#main-key", priv, d.Body); err != nil {
		_ = w.repo.MarkFailed(ctx, d.ID, 0, fmt.Sprintf("sign: %v", err), w.maxAttempts, backoff(d.Attempts))
		return
	}

	resp, err := w.client.Do(req)
	if err != nil {
		_ = w.repo.MarkFailed(ctx, d.ID, 0, err.Error(), w.maxAttempts, backoff(d.Attempts))
		return
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_ = w.repo.MarkDelivered(ctx, d.ID, resp.StatusCode)
		w.log.Info("delivered",
			zap.String("target", d.TargetInbox),
			zap.String("type", d.ActivityType),
			zap.Int("status", resp.StatusCode),
		)
		return
	}
	// Retry on 5xx / 429; give up on 4xx (except 408/429).
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && resp.StatusCode != 429 {
		_ = w.repo.MarkFailed(ctx, d.ID, resp.StatusCode, "client error", w.maxAttempts, 0)
		return
	}
	_ = w.repo.MarkFailed(ctx, d.ID, resp.StatusCode, "server error", w.maxAttempts, backoff(d.Attempts))
}

func backoff(attempts int32) time.Duration {
	// 30s, 2m, 8m, 32m, 2h ... capped at 12h.
	exp := math.Min(math.Pow(4, float64(attempts))*30, 12*60*60)
	return time.Duration(exp) * time.Second
}

// usernameFromURI extracts "<name>" from "<base>/users/<name>". Works for
// the URIs Plaza issues; we don't try to be general for arbitrary actor URIs.
func usernameFromURI(uri string) string {
	const seg = "/users/"
	idx := -1
	for i := 0; i+len(seg) <= len(uri); i++ {
		if uri[i:i+len(seg)] == seg {
			idx = i + len(seg)
			break
		}
	}
	if idx < 0 {
		return ""
	}
	name := uri[idx:]
	for i, c := range name {
		if c == '/' || c == '#' || c == '?' {
			return name[:i]
		}
	}
	return name
}

// BuildCreateNote turns a local post into a Create{Note} Activity, marshals
// it, and returns the body to deliver.
func BuildCreateNote(actorURI, postActivityID, content string, published time.Time, replyTo string) ([]byte, error) {
	now := time.Now().UTC()
	noteID := postActivityID
	activityID := postActivityID + "/activity"
	to := []string{apub.PublicCollection}
	cc := []string{actorURI + "/followers"}

	a := apub.Activity{
		Context:   []any{apub.ContextActivityStreams, apub.ContextSecurity},
		ID:        activityID,
		Type:      "Create",
		Actor:     actorURI,
		Published: now,
		To:        to,
		CC:        cc,
		Object: apub.Note{
			Type:         "Note",
			ID:           noteID,
			AttributedTo: actorURI,
			Content:      content,
			Published:    published,
			To:           to,
			CC:           cc,
			InReplyTo:    replyTo,
		},
	}
	return json.Marshal(a)
}
