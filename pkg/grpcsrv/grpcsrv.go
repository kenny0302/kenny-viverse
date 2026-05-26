// Package grpcsrv standardises gRPC server setup across Plaza services.
// Provides: OTel instrumentation, health endpoint, reflection (dev only),
// graceful shutdown helper.
package grpcsrv

import (
	"context"
	"fmt"
	"net"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"
)

type Config struct {
	Addr            string
	EnableReflection bool
}

// New builds an unstarted *grpc.Server with OTel + health + (optional)
// reflection. Register your service implementations on the returned server,
// then call Serve.
func New(cfg Config) (*grpc.Server, *health.Server) {
	s := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle: 5 * time.Minute,
			Time:              30 * time.Second,
			Timeout:           5 * time.Second,
		}),
	)
	hs := health.NewServer()
	healthv1.RegisterHealthServer(s, hs)
	if cfg.EnableReflection {
		reflection.Register(s)
	}
	return s, hs
}

// Serve starts listening on cfg.Addr. Blocks until s.GracefulStop or ctx.Done.
func Serve(ctx context.Context, s *grpc.Server, log *zap.Logger, addr string) error {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	errCh := make(chan error, 1)
	go func() {
		log.Info("grpc server listening", zap.String("addr", addr))
		errCh <- s.Serve(lis)
	}()
	select {
	case <-ctx.Done():
		log.Info("grpc graceful stop")
		stopped := make(chan struct{})
		go func() {
			s.GracefulStop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(10 * time.Second):
			log.Warn("graceful stop timed out — forcing")
			s.Stop()
		}
		return ctx.Err()
	case err := <-errCh:
		return err
	}
}
