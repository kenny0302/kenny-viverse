package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.uber.org/zap"

	"github.com/kenny0302/plaza/pkg/config"
	"github.com/kenny0302/plaza/pkg/logger"
	"github.com/kenny0302/plaza/pkg/natsbus"
	"github.com/kenny0302/plaza/pkg/pgxdb"
	"github.com/kenny0302/plaza/pkg/tracer"
	fedcfg "github.com/kenny0302/plaza/services/federation-svc/internal/config"
	"github.com/kenny0302/plaza/services/federation-svc/internal/delivery"
	"github.com/kenny0302/plaza/services/federation-svc/internal/handler"
	"github.com/kenny0302/plaza/services/federation-svc/internal/remotefetch"
	"github.com/kenny0302/plaza/services/federation-svc/internal/repo"
)

const serviceName = "federation-svc"

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	cfg := config.MustLoad[fedcfg.Config]("PLAZA")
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
		Name: "PLAZA_EVENTS", Subjects: []string{"post.>", "social.>"},
		Storage: jetstream.FileStorage, MaxAge: 7 * 24 * time.Hour,
	}); err != nil {
		lg.Fatal("ensure stream", zap.Error(err))
	}
	if _, err := natsbus.EnsureStream(ctx, js, jetstream.StreamConfig{
		Name:        "PLAZA_FEDERATION",
		Description: "Federation inbox events (work queue)",
		Subjects:    []string{"federation.>"},
		Storage:     jetstream.FileStorage,
		Retention:   jetstream.WorkQueuePolicy,
		MaxAge:      24 * time.Hour,
	}); err != nil {
		lg.Fatal("ensure federation stream", zap.Error(err))
	}

	r := repo.New(pool)
	fetcher := remotefetch.New(r, cfg.UserAgent)

	publish := func(subject string, payload any) error {
		body, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		pctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err = js.Publish(pctx, subject, body)
		return err
	}

	actorH := handler.NewActorHandler(r, cfg.Domain, cfg.BaseURL)
	inboxH := handler.NewInboxHandler(r, fetcher, publish, lg)

	router := chi.NewRouter()
	router.Use(chimw.RequestID)
	router.Use(chimw.RealIP)
	router.Use(chimw.Recoverer)
	router.Get("/.well-known/webfinger", actorH.WebFinger)
	router.Get("/users/{name}", actorH.Actor)
	router.Post("/inbox", inboxH.Handle)
	router.Post("/users/{name}/inbox", inboxH.Handle)
	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	server := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: otelhttp.NewHandler(router, "federation-svc",
			otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
				return r.Method + " " + r.URL.Path
			}),
		),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	enq := delivery.NewEnqueuer(js, r, lg)
	worker := delivery.NewWorker(r, cfg.UserAgent, int32(cfg.DeliveryMaxAttempt),
		cfg.DeliveryPollEvery, cfg.DeliveryTimeout, lg)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		lg.Info("federation HTTP listening", zap.String("addr", cfg.HTTPAddr))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			lg.Error("http listen", zap.Error(err))
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		if err := enq.Run(ctx); err != nil && err != context.Canceled {
			lg.Error("enqueuer", zap.Error(err))
		}
	}()
	go func() {
		defer wg.Done()
		if err := worker.Run(ctx, cfg.DeliveryWorkers); err != nil && err != context.Canceled {
			lg.Error("worker", zap.Error(err))
		}
	}()

	<-ctx.Done()
	lg.Info("shutting down")
	shCtx, sc := context.WithTimeout(context.Background(), 10*time.Second)
	defer sc()
	_ = server.Shutdown(shCtx)
	wg.Wait()
}
