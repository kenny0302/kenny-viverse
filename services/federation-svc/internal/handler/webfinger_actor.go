// Package handler serves the ActivityPub HTTP endpoints: WebFinger, Actor
// document, Inbox, Outbox. WebFinger and Actor are read-only and unauthenticated.
package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/kenny0302/plaza/pkg/apub"
	"github.com/kenny0302/plaza/services/federation-svc/internal/repo"
)

type ActorHandler struct {
	repo    *repo.Repo
	domain  string
	baseURL string
}

func NewActorHandler(r *repo.Repo, domain, baseURL string) *ActorHandler {
	return &ActorHandler{repo: r, domain: domain, baseURL: baseURL}
}

// GET /.well-known/webfinger?resource=acct:kenny@plaza.example
func (h *ActorHandler) WebFinger(w http.ResponseWriter, r *http.Request) {
	res := r.URL.Query().Get("resource")
	if res == "" {
		http.Error(w, "missing resource", http.StatusBadRequest)
		return
	}
	const pfx = "acct:"
	if !strings.HasPrefix(res, pfx) {
		http.Error(w, "unsupported scheme", http.StatusBadRequest)
		return
	}
	rest := strings.TrimPrefix(res, pfx)
	user, domain, ok := strings.Cut(rest, "@")
	if !ok || domain != h.domain {
		http.Error(w, "unknown resource", http.StatusNotFound)
		return
	}
	if _, err := h.repo.FindLocalActorByUsername(r.Context(), user); err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			http.Error(w, "user not found", http.StatusNotFound)
			return
		}
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	doc := apub.WebFinger{
		Subject: "acct:" + user + "@" + h.domain,
		Links: []apub.WebFingerLink{
			{Rel: "self", Type: apub.ContentTypeAS, Href: h.baseURL + "/users/" + user},
		},
	}
	w.Header().Set("Content-Type", "application/jrd+json")
	_ = json.NewEncoder(w).Encode(doc)
}

// GET /users/{name}
func (h *ActorHandler) Actor(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	a, err := h.repo.FindLocalActorByUsername(r.Context(), name)
	if err != nil {
		if errors.Is(err, repo.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	actorURL := h.baseURL + "/users/" + a.Username
	doc := apub.Actor{
		Context: []any{
			apub.ContextActivityStreams,
			apub.ContextSecurity,
		},
		ID:                actorURL,
		Type:              "Person",
		PreferredUsername: a.Username,
		Name:              a.DisplayName,
		Summary:           a.Bio,
		Inbox:             actorURL + "/inbox",
		Outbox:            actorURL + "/outbox",
		Followers:         actorURL + "/followers",
		Following:         actorURL + "/following",
		Endpoints:         apub.Endpoints{SharedInbox: h.baseURL + "/inbox"},
		PublicKey: apub.PublicKey{
			ID:           actorURL + "#main-key",
			Owner:        actorURL,
			PublicKeyPEM: a.PublicKeyPEM,
		},
	}
	if a.AvatarURL != "" {
		doc.Icon = &apub.Image{Type: "Image", URL: a.AvatarURL}
	}
	w.Header().Set("Content-Type", apub.ContentTypeAS)
	_ = json.NewEncoder(w).Encode(doc)
}
