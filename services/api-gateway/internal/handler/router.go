package handler

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/kenny0302/plaza/services/api-gateway/internal/middleware"
)

type Deps struct {
	JWTSecret []byte
	Issuer    string
	Auth      *AuthHandler
	Posts     *PostHandler
	Social    *SocialHandler
	Timeline  *TimelineHandler
}

func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)
	r.Use(chimw.Timeout(30 * 1e9)) // 30s

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	// Browser OAuth dance (HTML/302, NO JWT middleware).
	r.Group(func(r chi.Router) {
		r.Get("/auth/google/login", d.Auth.GoogleLogin)
		r.Get("/auth/google/callback", d.Auth.GoogleCallback)
	})

	// JSON API.
	r.Route("/api/v1", func(r chi.Router) {
		// Public (no auth)
		r.Post("/auth/dev/login", d.Auth.DevLogin)
		r.Post("/auth/refresh", d.Auth.Refresh)
		r.Get("/posts/{id}", d.Posts.Get)
		r.Get("/users/{id}/posts", d.Posts.ListByUser)
		r.Get("/timeline/public", d.Timeline.Public)
		r.Get("/timeline/user/{id}", d.Timeline.User)

		// Authenticated
		r.Group(func(r chi.Router) {
			r.Use(middleware.Auth(d.JWTSecret, d.Issuer))
			r.Get("/me", meHandler)
			r.Post("/posts", d.Posts.Create)
			r.Delete("/posts/{id}", d.Posts.Delete)
			r.Post("/users/{id}/follow", d.Social.Follow)
			r.Delete("/users/{id}/follow", d.Social.Unfollow)
			r.Get("/timeline/home", d.Timeline.Home)
		})
	})

	return otelhttp.NewHandler(r, "api-gateway",
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method + " " + r.URL.Path
		}),
	)
}

func meHandler(w http.ResponseWriter, r *http.Request) {
	u, _ := middleware.FromContext(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"account_id": u.AccountID,
		"username":   u.Username,
	})
}
