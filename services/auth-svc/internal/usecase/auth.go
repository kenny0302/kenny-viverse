// Package usecase wires the auth flow: take a provider-verified identity
// (or, in dev mode, a self-asserted one), upsert the local account, and
// issue a Plaza JWT pair.
//
// OAuth provider verification (Google ID token signature check) is done
// upstream by api-gateway. auth-svc trusts the provider_uid presented over
// internal mTLS — this matches the SDD trust boundary and keeps Google
// token-verification deps out of auth-svc.
package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/kenny0302/plaza/services/auth-svc/internal/adapter/outbound/jwtsigner"
	"github.com/kenny0302/plaza/services/auth-svc/internal/domain"
)

var (
	ErrDevDisabled = errors.New("dev login is disabled")
	ErrUnsupported = errors.New("unsupported provider")
)

type AccountRepo interface {
	FindByID(ctx context.Context, id int64) (domain.Account, error)
	UpsertByOAuth(ctx context.Context, provider, providerUID, email, displayName, avatar, preferred string) (domain.Account, error)
}

type Service struct {
	repo           AccountRepo
	signer         *jwtsigner.Signer
	accessTTL      time.Duration
	devEnabled     bool
	log            *zap.Logger
}

func NewService(repo AccountRepo, signer *jwtsigner.Signer, accessTTL time.Duration, devEnabled bool, log *zap.Logger) *Service {
	return &Service{repo: repo, signer: signer, accessTTL: accessTTL, devEnabled: devEnabled, log: log}
}

type TokenPair struct {
	Access    string
	Refresh   string
	AccessTTL time.Duration
	AccountID int64
	Username  string
}

func (s *Service) OAuthLogin(ctx context.Context, provider, providerUID, email, displayName, avatar string) (TokenPair, error) {
	if provider != "google" {
		return TokenPair{}, ErrUnsupported
	}
	if providerUID == "" || email == "" {
		return TokenPair{}, fmt.Errorf("provider_uid and email required")
	}
	acc, err := s.repo.UpsertByOAuth(ctx, provider, providerUID, email, displayName, avatar, "")
	if err != nil {
		return TokenPair{}, fmt.Errorf("upsert: %w", err)
	}
	return s.issuePair(acc)
}

func (s *Service) DevLogin(ctx context.Context, username, email, displayName string) (TokenPair, error) {
	if !s.devEnabled {
		return TokenPair{}, ErrDevDisabled
	}
	if err := domain.ValidateUsername(username); err != nil {
		return TokenPair{}, err
	}
	if err := domain.ValidateEmail(email); err != nil {
		return TokenPair{}, err
	}
	acc, err := s.repo.UpsertByOAuth(ctx, "dev", username, email, displayName, "", username)
	if err != nil {
		return TokenPair{}, fmt.Errorf("upsert: %w", err)
	}
	return s.issuePair(acc)
}

func (s *Service) Refresh(ctx context.Context, refresh string) (TokenPair, error) {
	claims, err := s.signer.Parse(ctx, refresh, "refresh")
	if err != nil {
		return TokenPair{}, err
	}
	acc, err := s.repo.FindByID(ctx, claims.AccountID)
	if err != nil {
		return TokenPair{}, err
	}
	return s.issuePair(acc)
}

func (s *Service) Introspect(ctx context.Context, access string) (jwtsigner.Claims, error) {
	return s.signer.Parse(ctx, access, "access")
}

func (s *Service) Revoke(ctx context.Context, access string) error {
	return s.signer.Revoke(ctx, access)
}

func (s *Service) issuePair(acc domain.Account) (TokenPair, error) {
	access, refresh, err := s.signer.IssuePair(acc.ID, acc.Username)
	if err != nil {
		return TokenPair{}, fmt.Errorf("sign: %w", err)
	}
	s.log.Info("issued token pair", zap.Int64("acc", acc.ID), zap.String("un", acc.Username))
	return TokenPair{
		Access:    access,
		Refresh:   refresh,
		AccessTTL: s.accessTTL,
		AccountID: acc.ID,
		Username:  acc.Username,
	}, nil
}
