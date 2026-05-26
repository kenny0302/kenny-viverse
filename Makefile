DC := docker compose -f docker-compose.dev.yaml
PG_DSN ?= postgres://plaza:plaza@localhost:5432/plaza?sslmode=disable

.PHONY: help up down logs ps smoke test lint fmt tidy build migrate-up migrate-down migrate-status

help:
	@echo "Plaza dev targets:"
	@echo "  up              — bring up local stack (PG/Redis/NATS/OTel/Jaeger/Prom/Grafana)"
	@echo "  down            — tear down stack"
	@echo "  logs            — tail compose logs"
	@echo "  ps              — show running containers"
	@echo "  smoke           — run cmd/smoketest: validate PG/Redis/NATS/OTel wiring"
	@echo "  test            — go test -race"
	@echo "  lint            — golangci-lint"
	@echo "  fmt             — gofmt + goimports"
	@echo "  tidy            — go mod tidy"
	@echo "  build           — go build ./..."
	@echo "  migrate-up      — apply pending migrations"
	@echo "  migrate-down    — roll back last migration"
	@echo "  migrate-status  — show migration state"
	@echo
	@echo "UIs after 'make up': Grafana :3000  Jaeger :16686  Prom :9090"

up:
	$(DC) up -d

down:
	$(DC) down

logs:
	$(DC) logs -f --tail=100

ps:
	$(DC) ps

smoke:
	go run ./cmd/smoketest

test:
	go test ./... -race -count=1

lint:
	golangci-lint run ./...

fmt:
	gofmt -w -s .

tidy:
	go mod tidy

build:
	go build ./...

migrate-up:
	goose -dir migrations postgres "$(PG_DSN)" up

migrate-down:
	goose -dir migrations postgres "$(PG_DSN)" down

migrate-status:
	goose -dir migrations postgres "$(PG_DSN)" status
