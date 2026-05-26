package main

import (
	"context"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"

	socialv1 "github.com/kenny0302/plaza/gen/plaza/social/v1"
	"github.com/kenny0302/plaza/pkg/config"
	"github.com/kenny0302/plaza/pkg/grpcsrv"
	"github.com/kenny0302/plaza/pkg/logger"
	"github.com/kenny0302/plaza/pkg/natsbus"
	"github.com/kenny0302/plaza/pkg/outbox"
	"github.com/kenny0302/plaza/pkg/pgxdb"
	"github.com/kenny0302/plaza/pkg/tracer"
	grpcsvc "github.com/kenny0302/plaza/services/social-svc/internal/adapter/inbound/grpcsvc"
	"github.com/kenny0302/plaza/services/social-svc/internal/adapter/outbound/repo"
	socialcfg "github.com/kenny0302/plaza/services/social-svc/internal/config"
	"github.com/kenny0302/plaza/services/social-svc/internal/usecase"
)

const serviceName = "social-svc"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg := config.MustLoad[socialcfg.Config]("PLAZA")
	lg := logger.New(serviceName, cfg.LogLevel)
	defer func() { _ = lg.Sync() }()

	shutdownTracer, err := tracer.Init(ctx, tracer.Config{
		ServiceName: serviceName, ServiceVersion: "0.1.0",
		Environment: cfg.Environment, Endpoint: cfg.OTELEndpoint, SampleRatio: cfg.OTELSample,
	})
	if err != nil {
		lg.Fatal("tracer", zap.Error(err))
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownTracer(c)
	}()

	pool, err := pgxdb.New(ctx, pgxdb.Config{DSN: cfg.PGDSN, MaxConns: 10})
	if err != nil {
		lg.Fatal("pg", zap.Error(err))
	}
	defer pool.Close()

	nc, js, err := natsbus.Connect(natsbus.Config{URL: cfg.NATSURL, Name: serviceName, Timeout: 5 * time.Second})
	if err != nil {
		lg.Fatal("nats", zap.Error(err))
	}
	defer nc.Close()
	if _, err := natsbus.EnsureStream(ctx, js, jetstream.StreamConfig{
		Name:     "PLAZA_EVENTS",
		Subjects: []string{"post.>", "social.>"},
		Storage:  jetstream.FileStorage,
		MaxAge:   7 * 24 * time.Hour,
	}); err != nil {
		lg.Fatal("ensure stream", zap.Error(err))
	}

	followRepo := repo.New(pool)
	svc := usecase.NewService(followRepo, pool, cfg.BaseURL, lg)

	server, hs := grpcsrv.New(grpcsrv.Config{EnableReflection: cfg.Environment != "prod"})
	socialv1.RegisterSocialServiceServer(server, grpcsvc.New(svc))
	hs.SetServingStatus(serviceName, 1)

	relay := outbox.NewRelay(pool, js, lg)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = relay.Run(ctx) }()
	go func() {
		defer wg.Done()
		if err := grpcsrv.Serve(ctx, server, lg, cfg.GRPCAddr); err != nil && err != context.Canceled {
			lg.Error("grpc serve", zap.Error(err))
			cancel()
		}
	}()
	wg.Wait()
}
