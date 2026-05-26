package handler

import (
	"encoding/json"
	"net/http"
	"time"

	authv1 "github.com/kenny0302/plaza/gen/plaza/auth/v1"
	"github.com/kenny0302/plaza/services/api-gateway/internal/oauth"
)

type AuthHandler struct {
	authClient authv1.AuthServiceClient
	google     *oauth.Google
	devEnabled bool
	frontendURL string
}

func NewAuthHandler(client authv1.AuthServiceClient, g *oauth.Google, devEnabled bool, frontendURL string) *AuthHandler {
	return &AuthHandler{
		authClient:  client,
		google:      g,
		devEnabled:  devEnabled,
		frontendURL: frontendURL,
	}
}

// GET /auth/google/login → 302 to Google.
func (h *AuthHandler) GoogleLogin(w http.ResponseWriter, r *http.Request) {
	if !h.google.Enabled() {
		http.Error(w, "google oauth not configured", http.StatusServiceUnavailable)
		return
	}
	url, state, err := h.google.AuthURL()
	if err != nil {
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "oauth_state",
		Value:    state,
		Path:     "/auth/google",
		MaxAge:   600,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, url, http.StatusFound)
}

// GET /auth/google/callback?code=&state=
func (h *AuthHandler) GoogleCallback(w http.ResponseWriter, r *http.Request) {
	if !h.google.Enabled() {
		http.Error(w, "google oauth not configured", http.StatusServiceUnavailable)
		return
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	cookie, _ := r.Cookie("oauth_state")
	cookieState := ""
	if cookie != nil {
		cookieState = cookie.Value
	}
	user, err := h.google.Exchange(r.Context(), code, state, cookieState)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// Clear state cookie.
	http.SetCookie(w, &http.Cookie{Name: "oauth_state", Path: "/auth/google", MaxAge: -1})

	resp, err := h.authClient.OAuthLogin(r.Context(), &authv1.OAuthLoginRequest{
		Provider:    "google",
		ProviderUid: user.Sub,
		Email:       user.Email,
		DisplayName: user.Name,
		AvatarUrl:   user.Picture,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeTokens(w, resp.GetAccessToken(), resp.GetRefreshToken(), resp.GetAccessTtlSeconds(), resp.GetAccountId(), resp.GetUsername())
}

// POST /api/v1/auth/dev/login   (dev only)
//
//	{"username":"...", "email":"...", "display_name":"..."}
func (h *AuthHandler) DevLogin(w http.ResponseWriter, r *http.Request) {
	if !h.devEnabled {
		http.Error(w, "dev login disabled", http.StatusForbidden)
		return
	}
	var body struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	resp, err := h.authClient.DevLogin(r.Context(), &authv1.DevLoginRequest{
		Username:    body.Username,
		Email:       body.Email,
		DisplayName: body.DisplayName,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeTokens(w, resp.GetAccessToken(), resp.GetRefreshToken(), resp.GetAccessTtlSeconds(), resp.GetAccountId(), resp.GetUsername())
}

// POST /api/v1/auth/refresh   {"refresh_token":"..."}
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	resp, err := h.authClient.Refresh(r.Context(), &authv1.RefreshRequest{
		RefreshToken: body.RefreshToken,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":       resp.GetAccessToken(),
		"refresh_token":      resp.GetRefreshToken(),
		"access_ttl_seconds": resp.GetAccessTtlSeconds(),
	})
}

func writeTokens(w http.ResponseWriter, access, refresh string, ttl, accID int64, username string) {
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":       access,
		"refresh_token":      refresh,
		"access_ttl_seconds": ttl,
		"account_id":         accID,
		"username":           username,
		"issued_at":          time.Now().UTC().Format(time.RFC3339),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
