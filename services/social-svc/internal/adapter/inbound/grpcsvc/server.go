package grpcsvc

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	socialv1 "github.com/kenny0302/plaza/gen/plaza/social/v1"
	"github.com/kenny0302/plaza/services/social-svc/internal/domain"
	"github.com/kenny0302/plaza/services/social-svc/internal/usecase"
)

type Server struct {
	socialv1.UnimplementedSocialServiceServer
	svc *usecase.Service
}

func New(svc *usecase.Service) *Server { return &Server{svc: svc} }

func (s *Server) Follow(ctx context.Context, req *socialv1.FollowRequest) (*socialv1.FollowResponse, error) {
	r, err := s.svc.Follow(ctx, req.GetFollowerId(), req.GetFolloweeKind(), req.GetFolloweeId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &socialv1.FollowResponse{State: r.State, ActivityId: r.ActivityID}, nil
}

func (s *Server) Unfollow(ctx context.Context, req *socialv1.UnfollowRequest) (*socialv1.UnfollowResponse, error) {
	if err := s.svc.Unfollow(ctx, req.GetFollowerId(), req.GetFolloweeKind(), req.GetFolloweeId()); err != nil {
		return nil, mapErr(err)
	}
	return &socialv1.UnfollowResponse{}, nil
}

func (s *Server) IsFollowing(ctx context.Context, req *socialv1.IsFollowingRequest) (*socialv1.IsFollowingResponse, error) {
	yes, state, err := s.svc.IsFollowing(ctx, req.GetFollowerId(), req.GetFolloweeKind(), req.GetFolloweeId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &socialv1.IsFollowingResponse{Following: yes, State: state}, nil
}

func (s *Server) ListFollowerIDs(ctx context.Context, req *socialv1.ListFollowerIDsRequest) (*socialv1.ListFollowerIDsResponse, error) {
	ids, err := s.svc.ListFollowerAccountIDs(ctx, req.GetFolloweeKind(), req.GetFolloweeId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &socialv1.ListFollowerIDsResponse{FollowerAccountIds: ids}, nil
}

func (s *Server) ListFollowingIDs(ctx context.Context, req *socialv1.ListFollowingIDsRequest) (*socialv1.ListFollowingIDsResponse, error) {
	ids, err := s.svc.ListFollowingAccountIDs(ctx, req.GetFollowerId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &socialv1.ListFollowingIDsResponse{FolloweeAccountIds: ids}, nil
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, domain.ErrInvalidKind), errors.Is(err, domain.ErrSelfFollow):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrFollowNotFound):
		return status.Error(codes.NotFound, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}
