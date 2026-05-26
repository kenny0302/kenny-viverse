package grpcsvc

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	authv1 "github.com/kenny0302/plaza/gen/plaza/auth/v1"
	"github.com/kenny0302/plaza/services/auth-svc/internal/domain"
	"github.com/kenny0302/plaza/services/auth-svc/internal/usecase"
)

type Server struct {
	authv1.UnimplementedAuthServiceServer
	svc *usecase.Service
}

func New(svc *usecase.Service) *Server { return &Server{svc: svc} }

func (s *Server) OAuthLogin(ctx context.Context, req *authv1.OAuthLoginRequest) (*authv1.OAuthLoginResponse, error) {
	pair, err := s.svc.OAuthLogin(ctx, req.GetProvider(), req.GetProviderUid(),
		req.GetEmail(), req.GetDisplayName(), req.GetAvatarUrl())
	if err != nil {
		return nil, mapErr(err)
	}
	return &authv1.OAuthLoginResponse{
		AccessToken:      pair.Access,
		RefreshToken:     pair.Refresh,
		AccessTtlSeconds: int64(pair.AccessTTL.Seconds()),
		AccountId:        pair.AccountID,
		Username:         pair.Username,
	}, nil
}

func (s *Server) DevLogin(ctx context.Context, req *authv1.DevLoginRequest) (*authv1.DevLoginResponse, error) {
	pair, err := s.svc.DevLogin(ctx, req.GetUsername(), req.GetEmail(), req.GetDisplayName())
	if err != nil {
		return nil, mapErr(err)
	}
	return &authv1.DevLoginResponse{
		AccessToken:      pair.Access,
		RefreshToken:     pair.Refresh,
		AccessTtlSeconds: int64(pair.AccessTTL.Seconds()),
		AccountId:        pair.AccountID,
		Username:         pair.Username,
	}, nil
}

func (s *Server) Refresh(ctx context.Context, req *authv1.RefreshRequest) (*authv1.RefreshResponse, error) {
	pair, err := s.svc.Refresh(ctx, req.GetRefreshToken())
	if err != nil {
		return nil, mapErr(err)
	}
	return &authv1.RefreshResponse{
		AccessToken:      pair.Access,
		RefreshToken:     pair.Refresh,
		AccessTtlSeconds: int64(pair.AccessTTL.Seconds()),
	}, nil
}

func (s *Server) Introspect(ctx context.Context, req *authv1.IntrospectRequest) (*authv1.IntrospectResponse, error) {
	claims, err := s.svc.Introspect(ctx, req.GetAccessToken())
	if err != nil {
		return &authv1.IntrospectResponse{Active: false}, nil
	}
	return &authv1.IntrospectResponse{
		Active:    true,
		AccountId: claims.AccountID,
		Username:  claims.Username,
		ExpiresAt: timestamppb.New(claims.ExpiresAt.Time),
	}, nil
}

func (s *Server) Revoke(ctx context.Context, req *authv1.RevokeRequest) (*authv1.RevokeResponse, error) {
	if err := s.svc.Revoke(ctx, req.GetAccessToken()); err != nil {
		return nil, mapErr(err)
	}
	return &authv1.RevokeResponse{}, nil
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, usecase.ErrDevDisabled):
		return status.Error(codes.PermissionDenied, err.Error())
	case errors.Is(err, usecase.ErrUnsupported):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrInvalidUsername),
		errors.Is(err, domain.ErrInvalidEmail):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrAccountNotFound):
		return status.Error(codes.NotFound, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}
