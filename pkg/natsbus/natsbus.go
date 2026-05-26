// Package natsbus wraps NATS + JetStream setup. Provides Connect for a
// resilient client (infinite reconnect) and EnsureStream for declarative
// stream provisioning — idempotent create-or-update so services can own their
// stream config in code.
package natsbus

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

type Config struct {
	URL     string
	Name    string
	Timeout time.Duration
}

// Connect establishes a NATS connection with reconnect-forever semantics and
// returns a JetStream context. Caller owns the *nats.Conn (defer Close).
func Connect(cfg Config) (*nats.Conn, jetstream.JetStream, error) {
	if cfg.URL == "" {
		return nil, nil, fmt.Errorf("natsbus: empty URL")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	nc, err := nats.Connect(cfg.URL,
		nats.Name(cfg.Name),
		nats.Timeout(cfg.Timeout),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
		nats.PingInterval(20*time.Second),
		nats.MaxPingsOutstanding(5),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("nats connect: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("jetstream: %w", err)
	}
	return nc, js, nil
}

// EnsureStream creates the stream if missing, otherwise updates it to match
// the given config. Returns the live Stream handle.
func EnsureStream(ctx context.Context, js jetstream.JetStream, cfg jetstream.StreamConfig) (jetstream.Stream, error) {
	s, err := js.Stream(ctx, cfg.Name)
	if err != nil {
		if errors.Is(err, jetstream.ErrStreamNotFound) {
			return js.CreateStream(ctx, cfg)
		}
		return nil, fmt.Errorf("lookup stream %q: %w", cfg.Name, err)
	}
	if _, err := js.UpdateStream(ctx, cfg); err != nil {
		return nil, fmt.Errorf("update stream %q: %w", cfg.Name, err)
	}
	return s, nil
}
