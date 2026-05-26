# Multi-stage Dockerfile, parameterised by SERVICE build-arg.
# Build with:
#   docker build -f deploy/docker/Dockerfile --build-arg SERVICE=post-svc -t plaza/post-svc:dev .
#
# Stage 1: build a static binary from ./services/${SERVICE}.
# Stage 2: copy to distroless (no shell, no libc surprises).
FROM golang:1.26-alpine AS build
ARG SERVICE
WORKDIR /src

# Cache modules separately for faster rebuilds.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
ENV CGO_ENABLED=0 GOOS=linux GOARCH=amd64
RUN test -n "$SERVICE" && \
    go build -trimpath -ldflags='-s -w -buildid=' \
        -o /out/app ./services/${SERVICE}/cmd/${SERVICE}

# Stage 2: minimal runtime.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]
