// Package usecase orchestrates post creation, lookup, and deletion. It owns
// the transactional-outbox flow: a single SQL transaction commits the post
// row and the outbox row together, so domain events are never lost relative
// to the durable state.
package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"go.uber.org/zap"

	"github.com/kenny0302/plaza/pkg/outbox"
	"github.com/kenny0302/plaza/services/post-svc/internal/domain"
)

// PostRepo is the outbound port. The repo implementation accepts a *pgx.Tx
// so the use case can compose the post insert and the outbox insert in the
// same transaction.
type PostRepo interface {
	CreateInTx(ctx context.Context, tx pgx.Tx, p domain.Post) (domain.Post, error)
	Get(ctx context.Context, id int64) (domain.Post, error)
	BatchGet(ctx context.Context, ids []int64) ([]domain.Post, error)
	ListByActor(ctx context.Context, actorID int64, limit int32, before time.Time) ([]domain.Post, error)
	SoftDeleteOwned(ctx context.Context, id, actorID int64) error
}

type Service struct {
	repo    PostRepo
	pool    *pgxpool.Pool
	baseURL string
	log     *zap.Logger
}

func NewService(repo PostRepo, pool *pgxpool.Pool, baseURL string, log *zap.Logger) *Service {
	return &Service{repo: repo, pool: pool, baseURL: baseURL, log: log}
}

// PostCreatedEvent is the canonical NATS payload for post.created.v1.
type PostCreatedEvent struct {
	SchemaVersion string         `json:"schema_version"`
	EventID       string         `json:"event_id"`
	OccurredAt    time.Time      `json:"occurred_at"`
	Post          PostEventBody  `json:"post"`
}

type PostEventBody struct {
	ID         int64      `json:"id"`
	ActivityID string     `json:"activity_id"`
	ActorKind  string     `json:"actor_kind"`
	ActorID    int64      `json:"actor_id"`
	Content    string     `json:"content"`
	Visibility string     `json:"visibility"`
	ReplyToID  *int64     `json:"reply_to_id,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// CreatePost validates input, generates a ULID-based activity ID, persists
// the post + outbox event in one tx, and returns the saved post.
func (s *Service) CreatePost(ctx context.Context, actorID int64, content, visibility string, replyToID *int64) (domain.Post, error) {
	now := time.Now().UTC()
	id := ulid.Make().String()
	activityID := fmt.Sprintf("%s/posts/%s", s.baseURL, id)

	post, err := domain.NewLocalPost(actorID, content, visibility, activityID, replyToID, now)
	if err != nil {
		return domain.Post{}, fmt.Errorf("validate: %w", err)
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.Post{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	saved, err := s.repo.CreateInTx(ctx, tx, post)
	if err != nil {
		return domain.Post{}, fmt.Errorf("repo create: %w", err)
	}

	evt := PostCreatedEvent{
		SchemaVersion: "1.0",
		EventID:       ulid.Make().String(),
		OccurredAt:    now,
		Post: PostEventBody{
			ID:         saved.ID,
			ActivityID: saved.ActivityID,
			ActorKind:  saved.ActorKind,
			ActorID:    saved.ActorID,
			Content:    saved.Content,
			Visibility: saved.Visibility,
			ReplyToID:  saved.ReplyToID,
			CreatedAt:  saved.CreatedAt,
		},
	}
	if _, err := outbox.Enqueue(ctx, tx, "post.created.v1", evt); err != nil {
		return domain.Post{}, fmt.Errorf("enqueue: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Post{}, fmt.Errorf("commit: %w", err)
	}
	s.log.Info("post created", zap.Int64("id", saved.ID), zap.Int64("actor", saved.ActorID))
	return saved, nil
}

func (s *Service) GetPost(ctx context.Context, id int64) (domain.Post, error) {
	return s.repo.Get(ctx, id)
}

func (s *Service) BatchGetPosts(ctx context.Context, ids []int64) ([]domain.Post, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.repo.BatchGet(ctx, ids)
}

func (s *Service) ListUserPosts(ctx context.Context, actorID int64, limit int32, before time.Time) ([]domain.Post, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	if before.IsZero() {
		before = time.Now().Add(365 * 24 * time.Hour)
	}
	return s.repo.ListByActor(ctx, actorID, limit, before)
}

func (s *Service) DeletePost(ctx context.Context, id, actorID int64) error {
	err := s.repo.SoftDeleteOwned(ctx, id, actorID)
	if err == nil {
		return nil
	}
	if errors.Is(err, domain.ErrPostNotFound) || errors.Is(err, domain.ErrNotOwner) {
		return err
	}
	return fmt.Errorf("delete: %w", err)
}
