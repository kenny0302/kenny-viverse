// Package repo persists accounts and oauth identities. UpsertByOAuth is the
// hot path on every login: it looks up the existing identity and creates a
// new account on first sight, all inside a single transaction so partial
// state can't leak.
package repo

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenny0302/plaza/services/auth-svc/internal/adapter/outbound/keygen"
	"github.com/kenny0302/plaza/services/auth-svc/internal/domain"
)

type AccountRepo struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *AccountRepo {
	return &AccountRepo{pool: pool}
}

// FindByID returns the canonical account by primary key.
func (r *AccountRepo) FindByID(ctx context.Context, id int64) (domain.Account, error) {
	var a domain.Account
	err := r.pool.QueryRow(ctx, `
		SELECT id, username, email, display_name, COALESCE(bio,''), COALESCE(avatar_url,''),
		       private_key_pem, public_key_pem, created_at
		  FROM accounts
		 WHERE id = $1`, id,
	).Scan(&a.ID, &a.Username, &a.Email, &a.DisplayName, &a.Bio, &a.AvatarURL,
		&a.PrivateKeyPEM, &a.PublicKeyPEM, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Account{}, domain.ErrAccountNotFound
	}
	return a, err
}

// UpsertByOAuth either returns the existing account associated with
// (provider, providerUID), or creates a brand new local actor (with
// freshly-minted RSA keypair) and links it. The username is derived from
// `preferred` if available, otherwise from the email local-part.
func (r *AccountRepo) UpsertByOAuth(ctx context.Context, provider, providerUID, email, displayName, avatar, preferred string) (domain.Account, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.Account{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Existing?
	var accID int64
	err = tx.QueryRow(ctx, `
		SELECT account_id FROM oauth_identities
		 WHERE provider = $1 AND provider_uid = $2`, provider, providerUID,
	).Scan(&accID)
	if err == nil {
		// Already linked → load and return.
		a, err := r.findByIDInTx(ctx, tx, accID)
		if err != nil {
			return domain.Account{}, err
		}
		return a, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Account{}, fmt.Errorf("lookup identity: %w", err)
	}

	username := proposeUsername(preferred, email)
	if err := domain.ValidateUsername(username); err != nil {
		return domain.Account{}, err
	}
	if err := domain.ValidateEmail(email); err != nil {
		return domain.Account{}, err
	}

	pair, err := keygen.GenerateRSA()
	if err != nil {
		return domain.Account{}, fmt.Errorf("keygen: %w", err)
	}

	// Insert account; on username conflict try a few suffixes.
	for i := 0; i < 5; i++ {
		err = tx.QueryRow(ctx, `
			INSERT INTO accounts (username, email, display_name, avatar_url,
			                     private_key_pem, public_key_pem)
			VALUES ($1, $2, $3, NULLIF($4,''), $5, $6)
			RETURNING id`,
			candidate(username, i), email, displayName, avatar,
			pair.PrivatePEM, pair.PublicPEM,
		).Scan(&accID)
		if err == nil {
			break
		}
		if !isUniqueViolation(err) {
			return domain.Account{}, fmt.Errorf("insert account: %w", err)
		}
	}
	if accID == 0 {
		return domain.Account{}, fmt.Errorf("could not allocate username after retries")
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO oauth_identities (account_id, provider, provider_uid)
		VALUES ($1, $2, $3)`, accID, provider, providerUID); err != nil {
		return domain.Account{}, fmt.Errorf("insert identity: %w", err)
	}

	a, err := r.findByIDInTx(ctx, tx, accID)
	if err != nil {
		return domain.Account{}, err
	}
	return a, tx.Commit(ctx)
}

func (r *AccountRepo) findByIDInTx(ctx context.Context, tx pgx.Tx, id int64) (domain.Account, error) {
	var a domain.Account
	err := tx.QueryRow(ctx, `
		SELECT id, username, email, display_name, COALESCE(bio,''), COALESCE(avatar_url,''),
		       private_key_pem, public_key_pem, created_at
		  FROM accounts WHERE id = $1`, id,
	).Scan(&a.ID, &a.Username, &a.Email, &a.DisplayName, &a.Bio, &a.AvatarURL,
		&a.PrivateKeyPEM, &a.PublicKeyPEM, &a.CreatedAt)
	return a, err
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "23505")
}

func candidate(base string, attempt int) string {
	if attempt == 0 {
		return base
	}
	return fmt.Sprintf("%s%d", base, attempt+1)
}

func proposeUsername(preferred, email string) string {
	if preferred != "" {
		preferred = strings.ToLower(strings.TrimSpace(preferred))
		preferred = strings.ReplaceAll(preferred, " ", "_")
		preferred = strings.ReplaceAll(preferred, ".", "_")
		if domain.ValidateUsername(preferred) == nil {
			return preferred
		}
	}
	local, _, _ := strings.Cut(email, "@")
	local = strings.ToLower(local)
	local = strings.ReplaceAll(local, ".", "_")
	if len(local) > 30 {
		local = local[:30]
	}
	if len(local) < 3 {
		local = "user_" + local
	}
	return local
}
