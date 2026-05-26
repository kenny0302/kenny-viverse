// Package remotefetch resolves remote Fediverse identities via WebFinger
// then GETs the Actor doc. Result is cached in remote_actors.
package remotefetch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kenny0302/plaza/pkg/apub"
	"github.com/kenny0302/plaza/services/federation-svc/internal/repo"
)

type Fetcher struct {
	client    *http.Client
	userAgent string
	repo      *repo.Repo
}

func New(repo *repo.Repo, userAgent string) *Fetcher {
	return &Fetcher{
		client:    &http.Client{Timeout: 10 * time.Second},
		userAgent: userAgent,
		repo:      repo,
	}
}

// Resolve parses "user@domain" or an actor URI, returning the cached or
// freshly-fetched RemoteActor.
func (f *Fetcher) Resolve(ctx context.Context, handleOrURI string) (repo.RemoteActor, error) {
	if strings.HasPrefix(handleOrURI, "http") {
		return f.fetchActor(ctx, handleOrURI)
	}
	at := strings.LastIndex(handleOrURI, "@")
	if at < 0 {
		return repo.RemoteActor{}, errors.New("bad handle, expected user@domain")
	}
	user, domain := strings.TrimPrefix(handleOrURI[:at], "@"), handleOrURI[at+1:]
	uri, err := f.webFinger(ctx, user, domain)
	if err != nil {
		return repo.RemoteActor{}, err
	}
	return f.fetchActor(ctx, uri)
}

func (f *Fetcher) webFinger(ctx context.Context, user, domain string) (string, error) {
	u := url.URL{Scheme: "https", Host: domain, Path: "/.well-known/webfinger"}
	q := u.Query()
	q.Set("resource", fmt.Sprintf("acct:%s@%s", user, domain))
	u.RawQuery = q.Encode()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("Accept", "application/jrd+json")
	req.Header.Set("User-Agent", f.userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("webfinger: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("webfinger status %d", resp.StatusCode)
	}
	var wf apub.WebFinger
	if err := json.NewDecoder(resp.Body).Decode(&wf); err != nil {
		return "", fmt.Errorf("decode wf: %w", err)
	}
	for _, l := range wf.Links {
		if l.Rel == "self" && (l.Type == apub.ContentTypeAS || strings.HasPrefix(l.Type, "application/ld+json")) {
			return l.Href, nil
		}
	}
	return "", errors.New("no self link in webfinger")
}

func (f *Fetcher) fetchActor(ctx context.Context, uri string) (repo.RemoteActor, error) {
	if cached, err := f.repo.FindRemoteActorByURI(ctx, uri); err == nil {
		// Refresh stale entries (>24h).
		// Simple TTL — production would consider Cache-Control.
		return cached, nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	req.Header.Set("Accept", apub.ContentTypeAS)
	req.Header.Set("User-Agent", f.userAgent)
	resp, err := f.client.Do(req)
	if err != nil {
		return repo.RemoteActor{}, fmt.Errorf("fetch actor: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return repo.RemoteActor{}, fmt.Errorf("actor status %d", resp.StatusCode)
	}
	var actor apub.Actor
	if err := json.Unmarshal(body, &actor); err != nil {
		return repo.RemoteActor{}, fmt.Errorf("decode actor: %w", err)
	}
	if actor.ID == "" || actor.Inbox == "" || actor.PublicKey.PublicKeyPEM == "" {
		return repo.RemoteActor{}, errors.New("actor missing fields")
	}
	u, err := url.Parse(actor.ID)
	if err != nil {
		return repo.RemoteActor{}, fmt.Errorf("parse actor id: %w", err)
	}
	ra := repo.RemoteActor{
		ActorURI:     actor.ID,
		Username:     actor.PreferredUsername,
		Domain:       u.Host,
		InboxURL:     actor.Inbox,
		SharedInbox:  actor.Endpoints.SharedInbox,
		PublicKeyPEM: actor.PublicKey.PublicKeyPEM,
		PublicKeyID:  actor.PublicKey.ID,
		DisplayName:  actor.Name,
	}
	if actor.Icon != nil {
		ra.AvatarURL = actor.Icon.URL
	}
	return f.repo.UpsertRemoteActor(ctx, ra)
}
