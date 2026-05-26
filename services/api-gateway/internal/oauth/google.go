// Package oauth wraps the Google OAuth2 dance for api-gateway.
//
// We use the userinfo endpoint to retrieve the verified user identity rather
// than parsing the ID token manually. This skips a JWKS dep on api-gateway
// while still relying on Google's HTTPS-protected userinfo for trust.
//
// State protection: a random opaque token in an HttpOnly cookie. Callback
// compares cookie value against query param.
package oauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	googleo "golang.org/x/oauth2/google"
)

type UserInfo struct {
	Sub      string `json:"sub"`
	Email    string `json:"email"`
	Verified bool   `json:"email_verified"`
	Name     string `json:"name"`
	Picture  string `json:"picture"`
}

type Google struct {
	cfg *oauth2.Config
}

func NewGoogle(clientID, clientSecret, redirectURL string) *Google {
	return &Google{
		cfg: &oauth2.Config{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			RedirectURL:  redirectURL,
			Endpoint:     googleo.Endpoint,
			Scopes:       []string{"openid", "email", "profile"},
		},
	}
}

func (g *Google) Enabled() bool { return g.cfg.ClientID != "" }

// AuthURL builds the authorize URL and returns it alongside the state value
// that should be set as an HttpOnly cookie.
func (g *Google) AuthURL() (url, state string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	state = base64.RawURLEncoding.EncodeToString(b)
	return g.cfg.AuthCodeURL(state, oauth2.AccessTypeOnline), state, nil
}

// Exchange validates state, exchanges code for tokens, and fetches userinfo.
func (g *Google) Exchange(ctx context.Context, code, state, cookieState string) (UserInfo, error) {
	if state == "" || cookieState == "" || state != cookieState {
		return UserInfo{}, errors.New("state mismatch")
	}
	tok, err := g.cfg.Exchange(ctx, code)
	if err != nil {
		return UserInfo{}, fmt.Errorf("exchange: %w", err)
	}
	client := g.cfg.Client(ctx, tok)
	client.Timeout = 10 * time.Second
	resp, err := client.Get("https://openidconnect.googleapis.com/v1/userinfo")
	if err != nil {
		return UserInfo{}, fmt.Errorf("userinfo: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return UserInfo{}, fmt.Errorf("userinfo status %d", resp.StatusCode)
	}
	var u UserInfo
	if err := json.NewDecoder(resp.Body).Decode(&u); err != nil {
		return UserInfo{}, fmt.Errorf("decode userinfo: %w", err)
	}
	if u.Sub == "" || u.Email == "" {
		return UserInfo{}, errors.New("userinfo missing sub/email")
	}
	return u, nil
}
