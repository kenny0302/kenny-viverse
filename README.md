# Plaza

> A self-hostable, ActivityPub-federated microblog — designed as a portfolio piece to showcase distributed-systems backend engineering.

**Stack**: Golang · PostgreSQL · Redis · NATS JetStream · Kubernetes · Istio · Rancher · OpenTelemetry · Prometheus · Grafana

詳細設計請見 [docs/SDD.md](docs/SDD.md)。

## Why Plaza?

Plaza 是一個小型但「production-shaped」的 Fediverse 微網誌伺服器。範圍刻意保持最小（發文、追蹤、Timeline、聯邦），但每一層的工程實踐都對齊真實的 consumer-scale 系統：

- **聯邦協定**：ActivityPub + HTTP Signature，可與 Mastodon/Pleroma 互通
- **事件驅動**：NATS JetStream fanout，producer/consumer 解耦
- **高併發 Timeline**：Redis ZSET fan-out-on-write + 冷熱分層
- **Clean Architecture**：每個服務獨立 domain / usecase / adapter 分層
- **全棧可觀測性**：OTel trace + Prom metrics + Grafana dashboard + SLI/SLO 告警
- **Service Mesh**：Istio mTLS、流量切分、retry/timeout 策略
- **GitOps**：Rancher 管 cluster，ArgoCD 管 deploy

## Project Status

✅ M0–M5 全部 implementation 完成。詳見 [docs/ROADMAP.md](docs/ROADMAP.md)。

| Layer | Done |
| --- | --- |
| 6 個 microservice (api-gateway / auth / post / social / timeline / federation) | Go, Clean Architecture, gRPC + HTTP |
| 4 條 proto (auth/post/social/timeline) + buf 自動 codegen | ✅ |
| ActivityPub federation (WebFinger + Actor + Inbox/Outbox + HTTP Sig sign/verify) | ✅ (httpsig 有 unit test) |
| NATS JetStream + transactional outbox + 至少一次保證 | ✅ |
| Redis ZSET fan-out-on-write timeline | ✅ |
| Helm chart + Istio (PeerAuth/DR/VS) + Dockerfile + ArgoCD ApplicationSet | ✅ |
| k6 load tests (smoke + write 50 TPS + read 500 RPS) + runbook + perf-report template | ✅ |
| OTel trace + Prom metrics + Grafana 連線 | ✅ wiring，dashboard JSON TBD |

## Quick Start

```bash
# 1. 啟動本機相依（PG / Redis / NATS / OTel / Jaeger / Prom / Grafana）
make up

# 2. 套用 migrations（需先 `go install github.com/pressly/goose/v3/cmd/goose@latest`）
make migrate-up

# 3. 驗證所有相依連得上
make smoke
# 預期：每個元件印出 "ok"，最後 "smoketest: all systems green ✓"
```

服務 UI：

| Service | URL |
| --- | --- |
| Grafana | http://localhost:3000 |
| Jaeger | http://localhost:16686 |
| Prometheus | http://localhost:9090 |
| NATS monitor | http://localhost:8222 |

## Running the full stack locally

```bash
# 1. Infra (PG / Redis / NATS / OTel / Jaeger / Prom / Grafana)
make up
make migrate-up

# 2. Generate proto (only after .proto edits)
buf generate

# 3. Set JWT secret (any 32 random bytes)
export PLAZA_JWT_SECRET=$(openssl rand -hex 32)
export PLAZA_AUTH_DEV_ENABLED=true     # dev-login bypass for OAuth
export PLAZA_PG_DSN="postgres://plaza:plaza@localhost:5432/plaza?sslmode=disable"
export PLAZA_NATS_URL="nats://localhost:4222"

# 4. Start services (each in its own shell, or use a process manager)
go run ./services/auth-svc/cmd/auth-svc      &   # :9090 (gRPC)
go run ./services/post-svc/cmd/post-svc      &   # :9091 (gRPC) + outbox relay
go run ./services/timeline-svc/cmd/timeline-svc &   # :9092 (gRPC) + NATS consumer
go run ./services/social-svc/cmd/social-svc  &   # :9093 (gRPC) + outbox relay
go run ./services/api-gateway/cmd/api-gateway &  # :8080 (REST)

# Federation (needs FEDERATION_DOMAIN + BASE_URL):
export PLAZA_FEDERATION_DOMAIN=plaza.localhost
export PLAZA_BASE_URL=http://plaza.localhost:8081
go run ./services/federation-svc/cmd/federation-svc &  # :8081 (HTTP)

# 5. Smoke test
k6 run -e BASE_URL=http://localhost:8080 test/k6/smoke.js
```

## Repo Layout

```
.
├── proto/                          ── ActivityPub-less internal gRPC schemas
├── gen/                            ── buf-generated Go code (committed)
├── pkg/                            ── shared libs
│   ├── apub/                       ── ActivityPub JSON-LD models
│   ├── httpsig/                    ── HTTP Signature sign + verify (tested)
│   ├── outbox/                     ── transactional outbox relay
│   ├── grpcsrv/  grpccli/          ── OTel-instrumented gRPC plumbing
│   ├── pgxdb/  rediscli/  natsbus/ ── client wrappers w/ tracing + ping-on-startup
│   ├── config/                     ── envconfig generic loader
│   ├── logger/                     ── zap + auto trace_id injection
│   └── tracer/                     ── OTel SDK setup
├── services/
│   ├── api-gateway/                ── REST, JWT middleware, gRPC fan-out, Google OAuth
│   ├── auth-svc/                   ── OAuth → JWT, RSA actor keygen, Redis revocation
│   ├── post-svc/                   ── post CRUD, ULID-keyed activity_id, outbox writer
│   ├── timeline-svc/               ── NATS consumer + Redis ZSET fan-out + hydration
│   ├── social-svc/                 ── follow/unfollow + emit social.* events
│   └── federation-svc/             ── WebFinger / Actor / Inbox / Outbox + delivery worker
├── migrations/                     ── goose SQL (accounts, posts, outbox, follows, federation)
├── deploy/
│   ├── docker/Dockerfile           ── multi-stage, distroless, --build-arg SERVICE=…
│   ├── charts/plaza-service/       ── one Helm chart, per-svc values overlay
│   ├── envs/dev/values/            ── per-service values
│   ├── envs/dev/cluster/           ── Namespace + PeerAuthentication + Gateway + Secret
│   ├── argocd/plaza.yaml           ── ApplicationSet driving all 6 services
│   └── observability/              ── otel-collector + prometheus config
├── test/k6/                        ── smoke + write-load + read-load scripts
├── docs/
│   ├── SDD.md  ROADMAP.md
│   ├── adr/                        ── 001 NATS, 007 shared DB
│   ├── runbook/                    ── incident response playbooks
│   └── perf-report-template.md
├── docker-compose.dev.yaml
├── Makefile  buf.yaml  buf.gen.yaml  sqlc.yaml  .golangci.yaml
└── .github/workflows/ci.yaml
```
