// Package repo is the outbound adapter that persists posts to PostgreSQL via
// raw pgx. Queries are kept inline (small surface area; sqlc deferred until
// the query count justifies the codegen step).
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenny0302/plaza/services/post-svc/internal/domain"
)

type PostRepo struct {
	pool *pgxpool.Pool
}

func NewPostRepo(pool *pgxpool.Pool) *PostRepo {
	return &PostRepo{pool: pool}
}

const insertSQL = `
INSERT INTO posts (activity_id, origin, actor_kind, actor_id, content, visibility, reply_to_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id, created_at`

func (r *PostRepo) CreateInTx(ctx context.Context, tx pgx.Tx, p domain.Post) (domain.Post, error) {
	err := tx.QueryRow(ctx, insertSQL,
		p.ActivityID, p.Origin, p.ActorKind, p.ActorID,
		p.Content, p.Visibility, p.ReplyToID, p.CreatedAt,
	).Scan(&p.ID, &p.CreatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.Post{}, fmt.Errorf("duplicate activity_id: %w", err)
		}
		return domain.Post{}, fmt.Errorf("insert: %w", err)
	}
	return p, nil
}

const selectByIDSQL = `
SELECT id, activity_id, origin, actor_kind, actor_id, content, visibility,
       reply_to_id, created_at, deleted_at
  FROM posts
 WHERE id = $1 AND deleted_at IS NULL`

func (r *PostRepo) Get(ctx context.Context, id int64) (domain.Post, error) {
	var p domain.Post
	err := r.pool.QueryRow(ctx, selectByIDSQL, id).Scan(
		&p.ID, &p.ActivityID, &p.Origin, &p.ActorKind, &p.ActorID,
		&p.Content, &p.Visibility, &p.ReplyToID, &p.CreatedAt, &p.DeletedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Post{}, domain.ErrPostNotFound
	}
	if err != nil {
		return domain.Post{}, fmt.Errorf("select by id: %w", err)
	}
	return p, nil
}

const selectByIDsSQL = `
SELECT id, activity_id, origin, actor_kind, actor_id, content, visibility,
       reply_to_id, created_at, deleted_at
  FROM posts
 WHERE id = ANY($1) AND deleted_at IS NULL`

func (r *PostRepo) BatchGet(ctx context.Context, ids []int64) ([]domain.Post, error) {
	rows, err := r.pool.Query(ctx, selectByIDsSQL, ids)
	if err != nil {
		return nil, fmt.Errorf("batch select: %w", err)
	}
	defer rows.Close()
	return scanPosts(rows)
}

const listByActorSQL = `
SELECT id, activity_id, origin, actor_kind, actor_id, content, visibility,
       reply_to_id, created_at, deleted_at
  FROM posts
 WHERE actor_kind = 'local'
   AND actor_id = $1
   AND created_at < $2
   AND deleted_at IS NULL
 ORDER BY created_at DESC
 LIMIT $3`

func (r *PostRepo) ListByActor(ctx context.Context, actorID int64, limit int32, before time.Time) ([]domain.Post, error) {
	rows, err := r.pool.Query(ctx, listByActorSQL, actorID, before, limit)
	if err != nil {
		return nil, fmt.Errorf("list by actor: %w", err)
	}
	defer rows.Close()
	return scanPosts(rows)
}

const softDeleteSQL = `
UPDATE posts
   SET deleted_at = now()
 WHERE id = $1 AND deleted_at IS NULL
   AND actor_kind = 'local' AND actor_id = $2`

func (r *PostRepo) SoftDeleteOwned(ctx context.Context, id, actorID int64) error {
	tag, err := r.pool.Exec(ctx, softDeleteSQL, id, actorID)
	if err != nil {
		return fmt.Errorf("soft delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Could be not-found, already-deleted, or not-owner — distinguish by
		// a follow-up read so the caller gets a useful error.
		var ownerID int64
		err := r.pool.QueryRow(ctx,
			`SELECT actor_id FROM posts WHERE id=$1 AND deleted_at IS NULL`, id,
		).Scan(&ownerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrPostNotFound
		}
		if err != nil {
			return fmt.Errorf("probe: %w", err)
		}
		if ownerID != actorID {
			return domain.ErrNotOwner
		}
		return domain.ErrPostNotFound
	}
	return nil
}

func scanPosts(rows pgx.Rows) ([]domain.Post, error) {
	var out []domain.Post
	for rows.Next() {
		var p domain.Post
		if err := rows.Scan(
			&p.ID, &p.ActivityID, &p.Origin, &p.ActorKind, &p.ActorID,
			&p.Content, &p.Visibility, &p.ReplyToID, &p.CreatedAt, &p.DeletedAt,
		); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
