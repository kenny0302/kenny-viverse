// Package jwtsigner issues and validates Plaza JWTs (HS256). Refresh tokens
// share the same struct but carry a `typ=refresh` claim and a longer TTL.
// Revocation list lives in Redis (`revoked:{jti}`) with TTL == remaining
// lifetime so memory is bounded.
package jwtsigner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var ErrTokenInvalid = errors.New("token invalid")

type Claims struct {
	AccountID int64  `json:"acc"`
	Username  string `json:"un"`
	TokenType string `json:"typ"` // "access" | "refresh"
	jwt.RegisteredClaims
}

type Signer struct {
	secret     []byte
	issuer     string
	accessTTL  time.Duration
	refreshTTL time.Duration
	redis      *redis.Client
}

func New(secret, issuer string, accessTTL, refreshTTL time.Duration, rc *redis.Client) *Signer {
	return &Signer{
		secret:     []byte(secret),
		issuer:     issuer,
		accessTTL:  accessTTL,
		refreshTTL: refreshTTL,
		redis:      rc,
	}
}

// IssuePair issues access + refresh tokens for the given account.
func (s *Signer) IssuePair(accountID int64, username string) (access string, refresh string, err error) {
	now := time.Now()
	access, err = s.issue(accountID, username, "access", s.accessTTL, now)
	if err != nil {
		return "", "", err
	}
	refresh, err = s.issue(accountID, username, "refresh", s.refreshTTL, now)
	return access, refresh, err
}

func (s *Signer) issue(accountID int64, username, typ string, ttl time.Duration, now time.Time) (string, error) {
	c := Claims{
		AccountID: accountID,
		Username:  username,
		TokenType: typ,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    s.issuer,
			Subject:   fmt.Sprintf("%d", accountID),
			ID:        uuid.NewString(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			NotBefore: jwt.NewNumericDate(now),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	return tok.SignedString(s.secret)
}

// Parse validates signature, expiry, and revocation list. Returns claims on
// success. The expected token type is enforced.
func (s *Signer) Parse(ctx context.Context, raw, expectedType string) (Claims, error) {
	tok, err := jwt.ParseWithClaims(raw, &Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected alg: %v", t.Header["alg"])
		}
		return s.secret, nil
	}, jwt.WithIssuer(s.issuer), jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !tok.Valid {
		return Claims{}, ErrTokenInvalid
	}
	claims, ok := tok.Claims.(*Claims)
	if !ok || claims.TokenType != expectedType {
		return Claims{}, ErrTokenInvalid
	}
	if s.redis != nil {
		n, err := s.redis.Exists(ctx, "revoked:"+claims.ID).Result()
		if err == nil && n > 0 {
			return Claims{}, ErrTokenInvalid
		}
	}
	return *claims, nil
}

// Revoke writes the jti to Redis with TTL = remaining lifetime.
func (s *Signer) Revoke(ctx context.Context, raw string) error {
	if s.redis == nil {
		return errors.New("revocation requires redis")
	}
	tok, _, err := jwt.NewParser().ParseUnverified(raw, &Claims{})
	if err != nil {
		return ErrTokenInvalid
	}
	c, ok := tok.Claims.(*Claims)
	if !ok || c.ExpiresAt == nil {
		return ErrTokenInvalid
	}
	ttl := time.Until(c.ExpiresAt.Time)
	if ttl <= 0 {
		return nil
	}
	return s.redis.Set(ctx, "revoked:"+c.ID, "1", ttl).Err()
}
