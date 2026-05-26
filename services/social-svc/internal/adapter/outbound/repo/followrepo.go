package repo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenny0302/plaza/services/social-svc/internal/domain"
)

type Follow struct {
	ID            int64
	FollowerKind  string
	FollowerID    int64
	FolloweeKind  string
	FolloweeID    int64
	State         string
	ActivityID    string
}

type FollowRepo struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *FollowRepo { return &FollowRepo{pool: pool} }

// UpsertInTx inserts a new follow row; on conflict returns the existing one.
// Local→local follows are auto-accepted; local→remote and remote→local start
// as 'pending' and transition via Accept activities (M3).
func (r *FollowRepo) UpsertInTx(ctx context.Context, tx pgx.Tx, f Follow) (Follow, error) {
	state := domain.StatePending
	if f.FollowerKind == domain.KindLocal && f.FolloweeKind == domain.KindLocal {
		state = domain.StateAccepted
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO follows (follower_kind, follower_id, followee_kind, followee_id,
		                     state, activity_id)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (follower_kind, follower_id, followee_kind, followee_id)
		DO UPDATE SET state = follows.state
		RETURNING id, state, activity_id`,
		f.FollowerKind, f.FollowerID, f.FolloweeKind, f.FolloweeID, state, f.ActivityID,
	).Scan(&f.ID, &f.State, &f.ActivityID)
	if err != nil {
		return Follow{}, fmt.Errorf("upsert follow: %w", err)
	}
	return f, nil
}

func (r *FollowRepo) DeleteInTx(ctx context.Context, tx pgx.Tx, followerKind string, followerID int64, followeeKind string, followeeID int64) error {
	tag, err := tx.Exec(ctx, `
		DELETE FROM follows
		 WHERE follower_kind=$1 AND follower_id=$2
		   AND followee_kind=$3 AND followee_id=$4`,
		followerKind, followerID, followeeKind, followeeID,
	)
	if err != nil {
		return fmt.Errorf("delete follow: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrFollowNotFound
	}
	return nil
}

func (r *FollowRepo) IsFollowing(ctx context.Context, followerID int64, followeeKind string, followeeID int64) (bool, string, error) {
	var state string
	err := r.pool.QueryRow(ctx, `
		SELECT state FROM follows
		 WHERE follower_kind='local' AND follower_id=$1
		   AND followee_kind=$2 AND followee_id=$3`,
		followerID, followeeKind, followeeID,
	).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return true, state, nil
}

// ListAcceptedLocalFollowerIDs returns the account_ids of LOCAL accepted
// followers of (followeeKind, followeeID). Used by timeline-svc fanout.
func (r *FollowRepo) ListAcceptedLocalFollowerIDs(ctx context.Context, followeeKind string, followeeID int64) ([]int64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT follower_id FROM follows
		 WHERE followee_kind=$1 AND followee_id=$2
		   AND follower_kind='local'
		   AND state='accepted'`,
		followeeKind, followeeID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListAcceptedLocalFolloweeIDs returns the local accounts that followerID
// follows (kind=local). Used by timeline backfill and home feed.
func (r *FollowRepo) ListAcceptedLocalFolloweeIDs(ctx context.Context, followerID int64) ([]int64, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT followee_id FROM follows
		 WHERE follower_kind='local' AND follower_id=$1
		   AND followee_kind='local'
		   AND state='accepted'`, followerID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
