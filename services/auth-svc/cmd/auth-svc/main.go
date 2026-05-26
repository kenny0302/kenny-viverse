package main

import (
	"context"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	authv1 "github.com/kenny0302/plaza/gen/plaza/auth/v1"
	"github.com/kenny0302/plaza/pkg/config"
	"github.com/kenny0302/plaza/pkg/grpcsrv"
	"github.com/kenny0302/plaza/pkg/logger"
	"github.com/kenny0302/plaza/pkg/pgxdb"
	"github.com/kenny0302/plaza/pkg/rediscli"
	"github.com/kenny0302/plaza/pkg/tracer"
	grpcsvc "github.com/kenny0302/plaza/services/auth-svc/internal/adapter/inbound/grpcsvc"
	"github.com/kenny0302/plaza/services/auth-svc/internal/adapter/outbound/jwtsigner"
	"github.com/kenny0302/plaza/services/auth-svc/internal/adapter/outbound/repo"
	authcfg "github.com/kenny0302/plaza/services/auth-svc/internal/config"
	"github.com/kenny0302/plaza/services/auth-svc/internal/usecase"
)

const serviceName = "auth-svc"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg := config.MustLoad[authcfg.Config]("PLAZA")
	lg := logger.New(serviceName, cfg.LogLevel)
	defer func() { _ = lg.Sync() }()

	shutdownTracer, err := tracer.Init(ctx, tracer.Config{
		ServiceName:    serviceName,
		ServiceVersion: "0.1.0",
		Environment:    cfg.Environment,
		Endpoint:       cfg.OTELEndpoint,
		SampleRatio:    cfg.OTELSample,
	})
	if err != nil {
		lg.Fatal("init tracer", zap.Error(err))
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownTracer(c)
	}()

	pool, err := pgxdb.New(ctx, pgxdb.Config{DSN: cfg.PGDSN, MaxConns: 10, MinConns: 2})
	if err != nil {
		lg.Fatal("pg", zap.Error(err))
	}
	defer pool.Close()

	rc, err := rediscli.New(ctx, rediscli.Config{Addr: cfg.RedisAddr})
	if err != nil {
		lg.Fatal("redis", zap.Error(err))
	}
	defer func() { _ = rc.Close() }()

	signer := jwtsigner.New(cfg.JWTSecret, cfg.Issuer, cfg.AccessTTL, cfg.RefreshTTL, rc)
	accountRepo := repo.New(pool)
	svc := usecase.NewService(accountRepo, signer, cfg.AccessTTL, cfg.DevAuthEnabled, lg)

	server, hs := grpcsrv.New(grpcsrv.Config{EnableReflection: cfg.Environment != "prod"})
	authv1.RegisterAuthServiceServer(server, grpcsvc.New(svc))
	hs.SetServingStatus(serviceName, 1)

	if cfg.DevAuthEnabled {
		lg.Warn("AUTH_DEV_ENABLED is on — disable in prod")
	}
	if err := grpcsrv.Serve(ctx, server, lg, cfg.GRPCAddr); err != nil && err != context.Canceled {
		lg.Error("grpc serve", zap.Error(err))
	}
}
