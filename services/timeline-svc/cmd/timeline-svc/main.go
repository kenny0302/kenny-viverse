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
	socialv1 "github.com/kenny0302/plaza/gen/plaza/social/v1"
	timelinev1 "github.com/kenny0302/plaza/gen/plaza/timeline/v1"
	"github.com/kenny0302/plaza/pkg/config"
	"github.com/kenny0302/plaza/pkg/grpccli"
	"github.com/kenny0302/plaza/pkg/grpcsrv"
	"github.com/kenny0302/plaza/pkg/logger"
	"github.com/kenny0302/plaza/pkg/natsbus"
	"github.com/kenny0302/plaza/pkg/rediscli"
	"github.com/kenny0302/plaza/pkg/tracer"
	grpcsvc "github.com/kenny0302/plaza/services/timeline-svc/internal/adapter/inbound/grpcsvc"
	"github.com/kenny0302/plaza/services/timeline-svc/internal/adapter/inbound/natsconsumer"
	tcfg "github.com/kenny0302/plaza/services/timeline-svc/internal/config"
	"github.com/kenny0302/plaza/services/timeline-svc/internal/redisrepo"
	"github.com/kenny0302/plaza/services/timeline-svc/internal/usecase"
)

const serviceName = "timeline-svc"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg := config.MustLoad[tcfg.Config]("PLAZA")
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

	rc, err := rediscli.New(ctx, rediscli.Config{Addr: cfg.RedisAddr, PoolSize: 20})
	if err != nil {
		lg.Fatal("redis", zap.Error(err))
	}
	defer func() { _ = rc.Close() }()

	nc, js, err := natsbus.Connect(natsbus.Config{URL: cfg.NATSURL, Name: serviceName, Timeout: 5 * time.Second})
	if err != nil {
		lg.Fatal("nats", zap.Error(err))
	}
	defer nc.Close()
	if _, err := natsbus.EnsureStream(ctx, js, jetstream.StreamConfig{
		Name: "PLAZA_EVENTS", Subjects: []string{"post.>", "social.>"},
		Storage: jetstream.FileStorage, MaxAge: 7 * 24 * time.Hour,
	}); err != nil {
		lg.Fatal("ensure stream", zap.Error(err))
	}

	socialConn, err := grpccli.Dial(cfg.SocialSvcAddr)
	if err != nil {
		lg.Fatal("dial social", zap.Error(err))
	}
	defer func() { _ = socialConn.Close() }()
	postConn, err := grpccli.Dial(cfg.PostSvcAddr)
	if err != nil {
		lg.Fatal("dial post", zap.Error(err))
	}
	defer func() { _ = postConn.Close() }()

	rr := redisrepo.New(rc, cfg.HomeCapSize)
	svc := usecase.NewService(rr, socialv1.NewSocialServiceClient(socialConn), postv1.NewPostServiceClient(postConn), lg)

	server, hs := grpcsrv.New(grpcsrv.Config{EnableReflection: cfg.Environment != "prod"})
	timelinev1.RegisterTimelineServiceServer(server, grpcsvc.New(svc))
	hs.SetServingStatus(serviceName, 1)

	consumer := natsconsumer.New(js, svc, lg)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := consumer.Run(ctx); err != nil && err != context.Canceled {
			lg.Error("consumer", zap.Error(err))
		}
	}()
	go func() {
		defer wg.Done()
		if err := grpcsrv.Serve(ctx, server, lg, cfg.GRPCAddr); err != nil && err != context.Canceled {
			lg.Error("grpc serve", zap.Error(err))
			cancel()
		}
	}()
	wg.Wait()
}
