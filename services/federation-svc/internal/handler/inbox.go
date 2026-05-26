// Inbox accepts ActivityPub Activities from remote servers. Flow:
//
//  1. Read body, verify HTTP Signature (digest + sig over signing string).
//    If the signer's public key is not yet cached, fetch the Actor doc.
//  2. Decode the top-level Activity.
//  3. Idempotency check by activity.id (inbox_processed).
//  4. Dispatch by Type. Each handler returns quickly; long-running work
//     is enqueued back into NATS via a federation.inbox.received event so
//     the inbox endpoint can respond 202 fast.
//
// We always respond 202 Accepted on a signature-valid request, even if the
// dispatcher fails — actual fanout happens via NATS retry.
package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"go.uber.org/zap"

	"github.com/kenny0302/plaza/pkg/apub"
	"github.com/kenny0302/plaza/pkg/httpsig"
	"github.com/kenny0302/plaza/services/federation-svc/internal/remotefetch"
	"github.com/kenny0302/plaza/services/federation-svc/internal/repo"
)

type InboxHandler struct {
	repo    *repo.Repo
	fetcher *remotefetch.Fetcher
	publish func(subject string, payload any) error
	log     *zap.Logger
}

func NewInboxHandler(r *repo.Repo, f *remotefetch.Fetcher, publish func(string, any) error, log *zap.Logger) *InboxHandler {
	return &InboxHandler{repo: r, fetcher: f, publish: publish, log: log}
}

func (h *InboxHandler) Handle(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20)) // 1 MiB cap
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}

	// Verify signature. Resolver: try cache; on miss, fetch the actor doc by
	// stripping the #fragment to get the actor URI.
	resolver := func(keyID string) (string, error) {
		pem, err := h.repo.FindPublicKey(r.Context(), keyID)
		if err == nil {
			return pem, nil
		}
		if !errors.Is(err, repo.ErrNotFound) {
			return "", err
		}
		actorURI := stripFragment(keyID)
		ra, err := h.fetcher.Resolve(r.Context(), actorURI)
		if err != nil {
			return "", err
		}
		return ra.PublicKeyPEM, nil
	}
	if err := httpsig.Verify(r, body, resolver, httpsig.VerifyOptions{RequireDigest: true}); err != nil {
		h.log.Warn("inbox signature invalid", zap.Error(err))
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	var act apub.Activity
	if err := json.Unmarshal(body, &act); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if act.ID == "" || act.Type == "" {
		http.Error(w, "missing id/type", http.StatusBadRequest)
		return
	}

	// Idempotency.
	already, err := h.repo.MarkInboxProcessed(r.Context(), act.ID, act.Type)
	if err != nil {
		h.log.Error("idempotency", zap.Error(err))
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	if already {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	// Enqueue dispatch for async processing. The federation worker picks up
	// federation.inbox.received.v1 messages and applies side effects.
	evt := map[string]any{
		"schema_version": "1.0",
		"activity_id":    act.ID,
		"activity_type":  act.Type,
		"actor":          act.Actor,
		"body":           json.RawMessage(body),
	}
	if err := h.publish("federation.inbox.received.v1", evt); err != nil {
		h.log.Error("publish inbox event", zap.Error(err))
		// Still 202: signature was valid and idempotency row is in; we'll
		// reconcile by re-reading inbox_processed if needed.
	}
	h.log.Info("inbox accepted",
		zap.String("type", act.Type),
		zap.String("activity_id", act.ID),
		zap.String("actor", act.Actor),
	)
	w.WriteHeader(http.StatusAccepted)
}

func stripFragment(uri string) string {
	for i, c := range uri {
		if c == '#' {
			return uri[:i]
		}
	}
	return uri
}
