package config

type Config struct {
	LogLevel     string  `envconfig:"LOG_LEVEL" default:"info"`
	Environment  string  `envconfig:"ENVIRONMENT" default:"dev"`
	OTELEndpoint string  `envconfig:"OTEL_EXPORTER_OTLP_ENDPOINT" default:"localhost:4317"`
	OTELSample   float64 `envconfig:"OTEL_SAMPLE_RATIO" default:"1.0"`

	GRPCAddr string `envconfig:"GRPC_ADDR" default:":9093"`
	BaseURL  string `envconfig:"BASE_URL" default:"http://localhost:8080"`

	PGDSN   string `envconfig:"PG_DSN" required:"true"`
	NATSURL string `envconfig:"NATS_URL" required:"true"`
}
