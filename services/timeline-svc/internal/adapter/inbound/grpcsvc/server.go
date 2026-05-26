package grpcsvc

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	timelinev1 "github.com/kenny0302/plaza/gen/plaza/timeline/v1"
	"github.com/kenny0302/plaza/services/timeline-svc/internal/usecase"
)

type Server struct {
	timelinev1.UnimplementedTimelineServiceServer
	svc *usecase.Service
}

func New(svc *usecase.Service) *Server { return &Server{svc: svc} }

func (s *Server) GetHome(ctx context.Context, req *timelinev1.GetHomeRequest) (*timelinev1.GetHomeResponse, error) {
	limit := req.GetLimit()
	if limit <= 0 {
		limit = 50
	}
	if req.GetAccountId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "account_id required")
	}
	page, err := s.svc.GetHome(ctx, req.GetAccountId(), limit, asTime(req.GetBefore()))
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &timelinev1.GetHomeResponse{
		Posts: page.Posts, HasMore: page.HasMore, NextCursor: timestampOrNil(page.NextCursor),
	}, nil
}

func (s *Server) GetUser(ctx context.Context, req *timelinev1.GetUserRequest) (*timelinev1.GetUserResponse, error) {
	limit := req.GetLimit()
	if limit <= 0 {
		limit = 50
	}
	if req.GetAccountId() == 0 {
		return nil, status.Error(codes.InvalidArgument, "account_id required")
	}
	page, err := s.svc.GetUser(ctx, req.GetAccountId(), limit, asTime(req.GetBefore()))
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &timelinev1.GetUserResponse{
		Posts: page.Posts, HasMore: page.HasMore, NextCursor: timestampOrNil(page.NextCursor),
	}, nil
}

func (s *Server) GetPublic(ctx context.Context, req *timelinev1.GetPublicRequest) (*timelinev1.GetPublicResponse, error) {
	limit := req.GetLimit()
	if limit <= 0 {
		limit = 50
	}
	page, err := s.svc.GetPublic(ctx, limit, asTime(req.GetBefore()))
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &timelinev1.GetPublicResponse{
		Posts: page.Posts, HasMore: page.HasMore, NextCursor: timestampOrNil(page.NextCursor),
	}, nil
}

func asTime(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

func timestampOrNil(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}
