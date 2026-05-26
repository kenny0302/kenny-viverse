package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	postv1 "github.com/kenny0302/plaza/gen/plaza/post/v1"
	"github.com/kenny0302/plaza/services/api-gateway/internal/middleware"
)

type PostHandler struct {
	posts postv1.PostServiceClient
}

func NewPostHandler(c postv1.PostServiceClient) *PostHandler {
	return &PostHandler{posts: c}
}

type postJSON struct {
	ID         int64     `json:"id"`
	ActivityID string    `json:"activity_id"`
	ActorID    int64     `json:"actor_id"`
	Content    string    `json:"content"`
	Visibility string    `json:"visibility"`
	CreatedAt  time.Time `json:"created_at"`
	ReplyToID  int64     `json:"reply_to_id,omitempty"`
}

func toJSON(p *postv1.Post) postJSON {
	return postJSON{
		ID:         p.GetId(),
		ActivityID: p.GetActivityId(),
		ActorID:    p.GetActorId(),
		Content:    p.GetContent(),
		Visibility: p.GetVisibility(),
		CreatedAt:  p.GetCreatedAt().AsTime(),
		ReplyToID:  p.GetReplyToId(),
	}
}

// POST /api/v1/posts   {"content":"...", "visibility":"public", "reply_to_id":0}
func (h *PostHandler) Create(w http.ResponseWriter, r *http.Request) {
	user, ok := middleware.FromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var body struct {
		Content    string `json:"content"`
		Visibility string `json:"visibility"`
		ReplyToID  int64  `json:"reply_to_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	resp, err := h.posts.CreatePost(r.Context(), &postv1.CreatePostRequest{
		ActorId:    user.AccountID,
		Content:    body.Content,
		Visibility: body.Visibility,
		ReplyToId:  body.ReplyToID,
	})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toJSON(resp.GetPost()))
}

// GET /api/v1/posts/{id}
func (h *PostHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
	resp, err := h.posts.GetPost(r.Context(), &postv1.GetPostRequest{Id: id})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(resp.GetPost()))
}

// DELETE /api/v1/posts/{id}
func (h *PostHandler) Delete(w http.ResponseWriter, r *http.Request) {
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
	if _, err := h.posts.DeletePost(r.Context(), &postv1.DeletePostRequest{
		Id: id, ActorId: user.AccountID,
	}); err != nil {
		mapGRPCErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GET /api/v1/users/{id}/posts?limit=&before=
func (h *PostHandler) ListByUser(w http.ResponseWriter, r *http.Request) {
	actorID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", http.StatusBadRequest)
		return
	}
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
	resp, err := h.posts.ListUserPosts(r.Context(), &postv1.ListUserPostsRequest{
		ActorId: actorID, Limit: limit, Before: before,
	})
	if err != nil {
		mapGRPCErr(w, err)
		return
	}
	out := make([]postJSON, 0, len(resp.GetPosts()))
	for _, p := range resp.GetPosts() {
		out = append(out, toJSON(p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"posts": out})
}

func mapGRPCErr(w http.ResponseWriter, err error) {
	st, ok := status.FromError(err)
	if !ok {
		http.Error(w, "internal", http.StatusInternalServerError)
		return
	}
	switch st.Code() {
	case codes.NotFound:
		http.Error(w, st.Message(), http.StatusNotFound)
	case codes.InvalidArgument:
		http.Error(w, st.Message(), http.StatusBadRequest)
	case codes.PermissionDenied:
		http.Error(w, st.Message(), http.StatusForbidden)
	case codes.Unauthenticated:
		http.Error(w, st.Message(), http.StatusUnauthorized)
	default:
		http.Error(w, st.Message(), http.StatusInternalServerError)
	}
	// Avoid unused import warning when codes.OK path never reaches.
	_ = errors.New
}
