package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	postv1 "github.com/kenny0302/plaza/gen/plaza/post/v1"
	timelinev1 "github.com/kenny0302/plaza/gen/plaza/timeline/v1"
	"github.com/kenny0302/plaza/services/api-gateway/internal/middleware"
)

type TimelineHandler struct {
	timeline timelinev1.TimelineServiceClient
}

func NewTimelineHandler(c timelinev1.TimelineServiceClient) *TimelineHandler {
	return &TimelineHandler{timeline: c}
}

// GET /api/v1/timeline/home?limit=&before=
func (h *TimelineHandler) Home(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.FromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	limit, before := parsePager(r)
	resp, err := h.timeline.GetHome(r.Context(), &timelinev1.GetHomeRequest{
		AccountId: user.AccountID, Limit: limit, Before: before,
	})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	writePosts(w, resp.GetPosts(), resp.GetHasMore(), resp.GetNextCursor())
}

// GET /api/v1/timeline/public
func (h *TimelineHandler) Public(w http.ResponseWriter, r *http.Request) {
	limit, before := parsePager(r)
	resp, err := h.timeline.GetPublic(r.Context(), &timelinev1.GetPublicRequest{
		Limit: limit, Before: before,
	})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	writePosts(w, resp.GetPosts(), resp.GetHasMore(), resp.GetNextCursor())
}

// GET /api/v1/timeline/user/{id}
func (h *TimelineHandler) User(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	limit, before := parsePager(r)
	resp, err := h.timeline.GetUser(r.Context(), &timelinev1.GetUserRequest{
		AccountId: id, Limit: limit, Before: before,
	})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	writePosts(w, resp.GetPosts(), resp.GetHasMore(), resp.GetNextCursor())
}

func parsePager(r *http.Request) (int64, *timestamppb.Timestamp) {
	limit := int64(50)
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 && n <= 100 {
			limit = n
		}
	}
	var before *timestamppb.Timestamp
	if v := r.URL.Query().Get("before"); v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			before = timestamppb.New(t)
		}
	}
	return limit, before
}

func writePosts(w http.ResponseWriter, posts []*postv1.Post, hasMore bool, next *timestamppb.Timestamp) {
	out := make([]postJSON, 0, len(posts))
	for _, p := range posts {
		out = append(out, toJSON(p))
	}
	body := map[string]any{"posts": out, "has_more": hasMore}
	if next != nil {
		body["next_cursor"] = next.AsTime()
	}
	writeJSON(w, http.StatusOK, body)
}
