package config

type Config struct {
	LogLevel     string  `envconfig:"LOG_LEVEL" default:"info"`
	Environment  string  `envconfig:"ENVIRONMENT" default:"dev"`
	OTELEndpoint string  `envconfig:"OTEL_EXPORTER_OTLP_ENDPOINT" default:"localhost:4317"`
	OTELSample   float64 `envconfig:"OTEL_SAMPLE_RATIO" default:"1.0"`

	GRPCAddr  string `envconfig:"GRPC_ADDR" default:":9092"`
	RedisAddr string `envconfig:"REDIS_ADDR" default:"localhost:6379"`
	NATSURL   string `envconfig:"NATS_URL" required:"true"`

	SocialSvcAddr string `envconfig:"SOCIAL_SVC_ADDR" default:"localhost:9093"`
	PostSvcAddr   string `envconfig:"POST_SVC_ADDR" default:"localhost:9091"`

	HomeCapSize int64 `envconfig:"HOME_CAP_SIZE" default:"1000"`
}
