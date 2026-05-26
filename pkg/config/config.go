// Package config loads strongly-typed service config from environment variables.
// Each service defines its own struct (with `envconfig:"..."` tags) and calls
// Load. Defaults live on the struct; required fields fail fast at startup.
package config

import (
	"fmt"

	"github.com/kelseyhightower/envconfig"
)

// Load populates T from the process environment, prefixed by prefix (e.g.
// "PLAZA" → looks for PLAZA_LOG_LEVEL etc.). Returns an error containing all
// missing required fields so an operator can fix env vars in one pass.
func Load[T any](prefix string) (T, error) {
	var c T
	if err := envconfig.Process(prefix, &c); err != nil {
		return c, fmt.Errorf("envconfig (prefix=%s): %w", prefix, err)
	}
	return c, nil
}

// MustLoad is Load that panics on error. Use only in main().
func MustLoad[T any](prefix string) T {
	c, err := Load[T](prefix)
	if err != nil {
		panic(err)
	}
	return c
}
