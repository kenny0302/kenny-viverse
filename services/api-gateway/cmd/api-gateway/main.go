package main

import (
	"context"
	"errors"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"

	authv1 "github.com/kenny0302/plaza/gen/plaza/auth/v1"
	postv1 "github.com/kenny0302/plaza/gen/plaza/post/v1"
	socialv1 "github.com/kenny0302/plaza/gen/plaza/social/v1"
	timelinev1 "github.com/kenny0302/plaza/gen/plaza/timeline/v1"
	"github.com/kenny0302/plaza/pkg/config"
	"github.com/kenny0302/plaza/pkg/grpccli"
	"github.com/kenny0302/plaza/pkg/logger"
	"github.com/kenny0302/plaza/pkg/tracer"
	gwcfg "github.com/kenny0302/plaza/services/api-gateway/internal/config"
	"github.com/kenny0302/plaza/services/api-gateway/internal/handler"
	"github.com/kenny0302/plaza/services/api-gateway/internal/oauth"
)

const serviceName = "api-gateway"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg := config.MustLoad[gwcfg.Config]("PLAZA")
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

	authConn, err := grpccli.Dial(cfg.AuthSvcAddr)
	if err != nil {
		lg.Fatal("dial auth", zap.Error(err))
	}
	defer func() { _ = authConn.Close() }()

	postConn, err := grpccli.Dial(cfg.PostSvcAddr)
	if err != nil {
		lg.Fatal("dial post", zap.Error(err))
	}
	defer func() { _ = postConn.Close() }()

	socialConn, err := grpccli.Dial(cfg.SocialSvcAddr)
	if err != nil {
		lg.Fatal("dial social", zap.Error(err))
	}
	defer func() { _ = socialConn.Close() }()

	timelineConn, err := grpccli.Dial(cfg.TimelineSvcAddr)
	if err != nil {
		lg.Fatal("dial timeline", zap.Error(err))
	}
	defer func() { _ = timelineConn.Close() }()

	authClient := authv1.NewAuthServiceClient(authConn)
	postClient := postv1.NewPostServiceClient(postConn)
	socialClient := socialv1.NewSocialServiceClient(socialConn)
	timelineClient := timelinev1.NewTimelineServiceClient(timelineConn)

	g := oauth.NewGoogle(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.GoogleRedirectURL)
	if g.Enabled() {
		lg.Info("Google OAuth enabled", zap.String("redirect", cfg.GoogleRedirectURL))
	}
	if cfg.DevAuthEnabled {
		lg.Warn("AUTH_DEV_ENABLED is on — disable in prod")
	}

	r := handler.NewRouter(handler.Deps{
		JWTSecret: []byte(cfg.JWTSecret),
		Issuer:    cfg.Issuer,
		Auth:      handler.NewAuthHandler(authClient, g, cfg.DevAuthEnabled, cfg.BaseURL),
		Posts:     handler.NewPostHandler(postClient),
		Social:    handler.NewSocialHandler(socialClient),
		Timeline:  handler.NewTimelineHandler(timelineClient),
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           r,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		lg.Info("api-gateway listening", zap.String("addr", cfg.HTTPAddr))
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		lg.Info("shutdown")
		shCtx, sc := context.WithTimeout(context.Background(), 10*time.Second)
		defer sc()
		_ = srv.Shutdown(shCtx)
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			lg.Error("listen", zap.Error(err))
		}
	}
}
