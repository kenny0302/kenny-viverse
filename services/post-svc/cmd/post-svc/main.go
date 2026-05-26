// post-svc binary.
//
// Responsibilities:
//   - serve PostService gRPC
//   - run outbox relay (publishes domain events to NATS JetStream)
//
// Wiring is done here, the Clean Architecture entry point.
package main

import (
	"context"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.uber.org/zap"

	postv1 "github.com/kenny0302/plaza/gen/plaza/post/v1"
	"github.com/kenny0302/plaza/pkg/config"
	"github.com/kenny0302/plaza/pkg/grpcsrv"
	"github.com/kenny0302/plaza/pkg/logger"
	"github.com/kenny0302/plaza/pkg/natsbus"
	"github.com/kenny0302/plaza/pkg/outbox"
	"github.com/kenny0302/plaza/pkg/pgxdb"
	"github.com/kenny0302/plaza/pkg/tracer"
	grpcsvc "github.com/kenny0302/plaza/services/post-svc/internal/adapter/inbound/grpcsvc"
	"github.com/kenny0302/plaza/services/post-svc/internal/adapter/outbound/repo"
	postcfg "github.com/kenny0302/plaza/services/post-svc/internal/config"
	"github.com/kenny0302/plaza/services/post-svc/internal/usecase"
)

const serviceName = "post-svc"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg := config.MustLoad[postcfg.Config]("PLAZA")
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

	pool, err := pgxdb.New(ctx, pgxdb.Config{DSN: cfg.PGDSN, MaxConns: 20, MinConns: 2})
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
		Name:        "PLAZA_EVENTS",
		Description: "Plaza domain events",
		Subjects:    []string{"post.>", "social.>"},
		Retention:   jetstream.LimitsPolicy,
		Storage:     jetstream.FileStorage,
		MaxAge:      7 * 24 * time.Hour,
		Replicas:    1,
	}); err != nil {
		lg.Fatal("ensure stream", zap.Error(err))
	}

	// Wire the use case.
	postRepo := repo.NewPostRepo(pool)
	svc := usecase.NewService(postRepo, pool, cfg.BaseURL, lg)

	server, hs := grpcsrv.New(grpcsrv.Config{EnableReflection: cfg.Environment != "prod"})
	postv1.RegisterPostServiceServer(server, grpcsvc.New(svc))
	hs.SetServingStatus(serviceName, 1)

	relay := outbox.NewRelay(pool, js, lg)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := relay.Run(ctx); err != nil && err != context.Canceled {
			lg.Error("relay", zap.Error(err))
		}
	}()
	go func() {
		defer wg.Done()
		if err := grpcsrv.Serve(ctx, server, lg, cfg.GRPCAddr); err != nil && err != context.Canceled {
			lg.Error("grpc serve", zap.Error(err))
			cancel()
		}
	}()

	<-ctx.Done()
	lg.Info("shutting down")
	wg.Wait()
}
