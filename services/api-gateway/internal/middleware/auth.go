// Package middleware contains cross-cutting HTTP middleware. The JWT auth
// middleware validates Plaza access tokens locally (shared HS256 secret with
// auth-svc) — this avoids a per-request gRPC introspect call. Revocation is
// not enforced on the fast path; that's a deliberate M1 trade-off (revoke
// takes effect at next refresh, max 15min window).
package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

type ctxKey string

const userKey ctxKey = "plaza/user"

type User struct {
	AccountID int64
	Username  string
}

type claims struct {
	AccountID int64  `json:"acc"`
	Username  string `json:"un"`
	TokenType string `json:"typ"`
	jwt.RegisteredClaims
}

func Auth(secret []byte, issuer string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, err := parseAuth(r, secret, issuer)
			if err != nil {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			ctx := context.WithValue(r.Context(), userKey, u)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func FromContext(ctx context.Context) (User, bool) {
	v, ok := ctx.Value(userKey).(User)
	return v, ok
}

func parseAuth(r *http.Request, secret []byte, issuer string) (User, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return User{}, errors.New("missing")
	}
	const pfx = "Bearer "
	if !strings.HasPrefix(h, pfx) {
		return User{}, errors.New("scheme")
	}
	raw := strings.TrimPrefix(h, pfx)
	tok, err := jwt.ParseWithClaims(raw, &claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("alg")
		}
		return secret, nil
	}, jwt.WithIssuer(issuer), jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !tok.Valid {
		return User{}, errors.New("invalid")
	}
	c, ok := tok.Claims.(*claims)
	if !ok || c.TokenType != "access" {
		return User{}, errors.New("wrong type")
	}
	return User{AccountID: c.AccountID, Username: c.Username}, nil
}
