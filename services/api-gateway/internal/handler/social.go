package handler

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	socialv1 "github.com/kenny0302/plaza/gen/plaza/social/v1"
	"github.com/kenny0302/plaza/services/api-gateway/internal/middleware"
)

type SocialHandler struct {
	social socialv1.SocialServiceClient
}

func NewSocialHandler(c socialv1.SocialServiceClient) *SocialHandler {
	return &SocialHandler{social: c}
}

// POST /api/v1/users/{id}/follow
func (h *SocialHandler) Follow(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.FromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	resp, err := h.social.Follow(r.Context(), &socialv1.FollowRequest{
		FollowerId:   user.AccountID,
		FolloweeKind: "local",
		FolloweeId:   id,
	})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state":       resp.GetState(),
		"activity_id": resp.GetActivityId(),
	})
}

// DELETE /api/v1/users/{id}/follow
func (h *SocialHandler) Unfollow(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.FromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	if _, err := h.social.Unfollow(r.Context(), &socialv1.UnfollowRequest{
		FollowerId: user.AccountID, FolloweeKind: "local", FolloweeId: id,
	}); err != nil {
		mapGRPCErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
