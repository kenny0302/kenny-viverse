// Package grpcsvc adapts the use case to the gRPC surface defined in
// plaza/post/v1. The thinness is deliberate: no business logic here, only
// translation between proto messages and domain types.
package grpcsvc

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	postv1 "github.com/kenny0302/plaza/gen/plaza/post/v1"
	"github.com/kenny0302/plaza/services/post-svc/internal/domain"
	"github.com/kenny0302/plaza/services/post-svc/internal/usecase"
)

type Server struct {
	postv1.UnimplementedPostServiceServer
	svc *usecase.Service
}

func New(svc *usecase.Service) *Server { return &Server{svc: svc} }

func (s *Server) CreatePost(ctx context.Context, req *postv1.CreatePostRequest) (*postv1.CreatePostResponse, error) {
	if req.GetActorId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "actor_id is required")
	}
	var replyTo *int64
	if req.GetReplyToId() != 0 {
		v := req.GetReplyToId()
		replyTo = &v
	}
	p, err := s.svc.CreatePost(ctx, req.GetActorId(), req.GetContent(), req.GetVisibility(), replyTo)
	if err != nil {
		return nil, mapErr(err)
	}
	return &postv1.CreatePostResponse{Post: toProto(p)}, nil
}

func (s *Server) GetPost(ctx context.Context, req *postv1.GetPostRequest) (*postv1.GetPostResponse, error) {
	p, err := s.svc.GetPost(ctx, req.GetId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &postv1.GetPostResponse{Post: toProto(p)}, nil
}

func (s *Server) BatchGetPosts(ctx context.Context, req *postv1.BatchGetPostsRequest) (*postv1.BatchGetPostsResponse, error) {
	posts, err := s.svc.BatchGetPosts(ctx, req.GetIds())
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*postv1.Post, 0, len(posts))
	for _, p := range posts {
		out = append(out, toProto(p))
	}
	return &postv1.BatchGetPostsResponse{Posts: out}, nil
}

func (s *Server) ListUserPosts(ctx context.Context, req *postv1.ListUserPostsRequest) (*postv1.ListUserPostsResponse, error) {
	var before time.Time
	if req.GetBefore() != nil {
		before = req.GetBefore().AsTime()
	}
	posts, err := s.svc.ListUserPosts(ctx, req.GetActorId(), int32(req.GetLimit()), before)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]*postv1.Post, 0, len(posts))
	for _, p := range posts {
		out = append(out, toProto(p))
	}
	return &postv1.ListUserPostsResponse{Posts: out}, nil
}

func (s *Server) DeletePost(ctx context.Context, req *postv1.DeletePostRequest) (*postv1.DeletePostResponse, error) {
	if err := s.svc.DeletePost(ctx, req.GetId(), req.GetActorId()); err != nil {
		return nil, mapErr(err)
	}
	return &postv1.DeletePostResponse{}, nil
}

func toProto(p domain.Post) *postv1.Post {
	var replyTo int64
	if p.ReplyToID != nil {
		replyTo = *p.ReplyToID
	}
	return &postv1.Post{
		Id:         p.ID,
		ActivityId: p.ActivityID,
		Origin:     p.Origin,
		ActorKind:  p.ActorKind,
		ActorId:    p.ActorID,
		Content:    p.Content,
		Visibility: p.Visibility,
		CreatedAt:  timestamppb.New(p.CreatedAt),
		ReplyToId:  replyTo,
	}
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrPostNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, domain.ErrNotOwner):
		return status.Error(codes.PermissionDenied, err.Error())
	case errors.Is(err, domain.ErrEmptyContent),
		errors.Is(err, domain.ErrContentTooLong),
		errors.Is(err, domain.ErrInvalidVis):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}
