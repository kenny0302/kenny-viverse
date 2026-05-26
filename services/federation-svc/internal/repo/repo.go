// Package repo is federation-svc's slice of the shared PG. It owns
// remote_actors, federation_deliveries, and inbox_processed; it READS from
// accounts and posts.
//
// Cross-service DB reads are allowed in Plaza for "identity-shaped" tables
// (accounts) and append-only event tables (posts). Writes outside this svc's
// own tables are not allowed (see ADR-007). Inserts to posts/follows for
// remote activities go through post-svc/social-svc gRPC.
package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repo struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool: pool} }

// LocalActor is the slice of accounts that federation needs to serve the
// Actor document and sign outbound activities.
type LocalActor struct {
	ID            int64
	Username      string
	DisplayName   string
	AvatarURL     string
	Bio           string
	PrivateKeyPEM string
	PublicKeyPEM  string
}

var ErrNotFound = errors.New("not found")

func (r *Repo) FindLocalActorByUsername(ctx context.Context, username string) (LocalActor, error) {
	var a LocalActor
	err := r.pool.QueryRow(ctx, `
		SELECT id, username, display_name, COALESCE(avatar_url,''), COALESCE(bio,''),
		       private_key_pem, public_key_pem
		  FROM accounts
		 WHERE username = $1`, username,
	).Scan(&a.ID, &a.Username, &a.DisplayName, &a.AvatarURL, &a.Bio, &a.PrivateKeyPEM, &a.PublicKeyPEM)
	if errors.Is(err, pgx.ErrNoRows) {
		return LocalActor{}, ErrNotFound
	}
	return a, err
}

type RemoteActor struct {
	ID            int64
	ActorURI      string
	Username      string
	Domain        string
	InboxURL      string
	SharedInbox   string
	PublicKeyPEM  string
	PublicKeyID   string
	DisplayName   string
	AvatarURL     string
}

func (r *Repo) UpsertRemoteActor(ctx context.Context, a RemoteActor) (RemoteActor, error) {
	err := r.pool.QueryRow(ctx, `
		INSERT INTO remote_actors (actor_uri, username, domain, inbox_url, shared_inbox,
		                          public_key_pem, public_key_id, display_name, avatar_url)
		VALUES ($1, $2, $3, $4, NULLIF($5,''), $6, $7, NULLIF($8,''), NULLIF($9,''))
		ON CONFLICT (actor_uri) DO UPDATE
		    SET inbox_url = EXCLUDED.inbox_url,
		        shared_inbox = EXCLUDED.shared_inbox,
		        public_key_pem = EXCLUDED.public_key_pem,
		        public_key_id = EXCLUDED.public_key_id,
		        display_name = EXCLUDED.display_name,
		        avatar_url = EXCLUDED.avatar_url,
		        fetched_at = now()
		RETURNING id`,
		a.ActorURI, a.Username, a.Domain, a.InboxURL, a.SharedInbox,
		a.PublicKeyPEM, a.PublicKeyID, a.DisplayName, a.AvatarURL,
	).Scan(&a.ID)
	return a, err
}

func (r *Repo) FindRemoteActorByURI(ctx context.Context, uri string) (RemoteActor, error) {
	var a RemoteActor
	var shared, displayName, avatar *string
	err := r.pool.QueryRow(ctx, `
		SELECT id, actor_uri, username, domain, inbox_url, shared_inbox,
		       public_key_pem, public_key_id, display_name, avatar_url
		  FROM remote_actors
		 WHERE actor_uri = $1`, uri,
	).Scan(&a.ID, &a.ActorURI, &a.Username, &a.Domain, &a.InboxURL, &shared,
		&a.PublicKeyPEM, &a.PublicKeyID, &displayName, &avatar)
	if errors.Is(err, pgx.ErrNoRows) {
		return RemoteActor{}, ErrNotFound
	}
	if shared != nil {
		a.SharedInbox = *shared
	}
	if displayName != nil {
		a.DisplayName = *displayName
	}
	if avatar != nil {
		a.AvatarURL = *avatar
	}
	return a, err
}

// FindPublicKey is the resolver used by httpsig.Verify. It looks up the
// remote actor's stored public key by keyId (which is the actor URI plus
// fragment, e.g. https://mastodon.social/users/foo#main-key).
func (r *Repo) FindPublicKey(ctx context.Context, keyID string) (string, error) {
	var pem string
	err := r.pool.QueryRow(ctx, `
		SELECT public_key_pem FROM remote_actors WHERE public_key_id = $1`, keyID,
	).Scan(&pem)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return pem, err
}

// Idempotency check + insert. Returns true if the activity was already seen.
func (r *Repo) MarkInboxProcessed(ctx context.Context, activityID, activityType string) (already bool, err error) {
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO inbox_processed (activity_id, activity_type)
		VALUES ($1, $2)
		ON CONFLICT (activity_id) DO NOTHING`, activityID, activityType,
	)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 0, nil
}

type Delivery struct {
	ID           int64
	ActivityID   string
	ActivityType string
	ActorURI     string
	TargetInbox  string
	Body         []byte
	Attempts     int32
}

func (r *Repo) EnqueueDelivery(ctx context.Context, d Delivery) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO federation_deliveries
		    (activity_id, activity_type, actor_uri, target_inbox, body)
		VALUES ($1, $2, $3, $4, $5)`,
		d.ActivityID, d.ActivityType, d.ActorURI, d.TargetInbox, d.Body,
	)
	return err
}

func (r *Repo) ClaimNextDeliveries(ctx context.Context, limit int) ([]Delivery, error) {
	rows, err := r.pool.Query(ctx, `
		UPDATE federation_deliveries
		   SET attempts = attempts + 1,
		       last_attempt_at = now()
		 WHERE id IN (
		     SELECT id FROM federation_deliveries
		      WHERE status='pending' AND next_retry_at <= now()
		      ORDER BY next_retry_at, id
		      LIMIT $1
		      FOR UPDATE SKIP LOCKED
		 )
		RETURNING id, activity_id, activity_type, actor_uri, target_inbox, body, attempts`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("claim: %w", err)
	}
	defer rows.Close()
	var out []Delivery
	for rows.Next() {
		var d Delivery
		if err := rows.Scan(&d.ID, &d.ActivityID, &d.ActivityType,
			&d.ActorURI, &d.TargetInbox, &d.Body, &d.Attempts); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repo) MarkDelivered(ctx context.Context, id int64, httpStatus int) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE federation_deliveries
		   SET status='success', http_status=$2
		 WHERE id=$1`, id, httpStatus)
	return err
}

func (r *Repo) MarkFailed(ctx context.Context, id int64, httpStatus int, errMsg string, maxAttempts int32, nextDelay time.Duration) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE federation_deliveries
		   SET status = CASE WHEN attempts >= $4 THEN 'failed' ELSE 'pending' END,
		       http_status = $2,
		       error = $3,
		       next_retry_at = now() + ($5 || ' seconds')::interval
		 WHERE id = $1`,
		id, httpStatus, errMsg, maxAttempts, fmt.Sprintf("%d", int(nextDelay.Seconds())),
	)
	return err
}

// LocalActorPosts returns last N local-public posts as a simple slice for
// outbox responses. Joins to derive actor_username.
type LocalPost struct {
	ID         int64
	ActivityID string
	ActorID    int64
	Username   string
	Content    string
	CreatedAt  time.Time
	ReplyToID  *int64
}

func (r *Repo) FindLocalPostByID(ctx context.Context, id int64) (LocalPost, error) {
	var p LocalPost
	err := r.pool.QueryRow(ctx, `
		SELECT p.id, p.activity_id, p.actor_id, a.username, p.content, p.created_at, p.reply_to_id
		  FROM posts p
		  JOIN accounts a ON a.id = p.actor_id
		 WHERE p.id = $1 AND p.origin='local' AND p.deleted_at IS NULL`, id,
	).Scan(&p.ID, &p.ActivityID, &p.ActorID, &p.Username, &p.Content, &p.CreatedAt, &p.ReplyToID)
	if errors.Is(err, pgx.ErrNoRows) {
		return LocalPost{}, ErrNotFound
	}
	return p, err
}

// Followees of a remote actor → returns the inbox URLs we need to deliver to
// when the local actor produces an outbound activity.
type DeliveryTarget struct {
	ActorURI    string
	Inbox       string
	SharedInbox string
}

// RemoteFollowersOf returns the remote_actors who follow the given local
// account. Used to build the recipient list for outbound Create activities.
func (r *Repo) RemoteFollowersOf(ctx context.Context, localActorID int64) ([]DeliveryTarget, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT ra.actor_uri, ra.inbox_url, COALESCE(ra.shared_inbox,'')
		  FROM follows f
		  JOIN remote_actors ra ON ra.id = f.follower_id
		 WHERE f.followee_kind = 'local'
		   AND f.followee_id = $1
		   AND f.follower_kind = 'remote'
		   AND f.state = 'accepted'`, localActorID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeliveryTarget
	for rows.Next() {
		var t DeliveryTarget
		if err := rows.Scan(&t.ActorURI, &t.Inbox, &t.SharedInbox); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
