package config

import "time"

type Config struct {
	LogLevel     string  `envconfig:"LOG_LEVEL" default:"info"`
	Environment  string  `envconfig:"ENVIRONMENT" default:"dev"`
	OTELEndpoint string  `envconfig:"OTEL_EXPORTER_OTLP_ENDPOINT" default:"localhost:4317"`
	OTELSample   float64 `envconfig:"OTEL_SAMPLE_RATIO" default:"1.0"`

	HTTPAddr string `envconfig:"HTTP_ADDR" default:":8081"`
	Domain   string `envconfig:"FEDERATION_DOMAIN" required:"true"` // e.g. "plaza.example"
	BaseURL  string `envconfig:"BASE_URL" required:"true"`           // e.g. "https://plaza.example"

	PGDSN   string `envconfig:"PG_DSN" required:"true"`
	NATSURL string `envconfig:"NATS_URL" required:"true"`

	// Outbound delivery tuning.
	DeliveryWorkers    int           `envconfig:"DELIVERY_WORKERS" default:"4"`
	DeliveryPollEvery  time.Duration `envconfig:"DELIVERY_POLL_EVERY" default:"500ms"`
	DeliveryMaxAttempt int           `envconfig:"DELIVERY_MAX_ATTEMPT" default:"8"`
	DeliveryTimeout    time.Duration `envconfig:"DELIVERY_TIMEOUT" default:"15s"`

	UserAgent string `envconfig:"FED_USER_AGENT" default:"Plaza/0.1 (+https://github.com/kenny0302/plaza)"`
}
