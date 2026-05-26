-- +goose Up
-- +goose StatementBegin
CREATE TABLE remote_actors (
    id              BIGSERIAL PRIMARY KEY,
    actor_uri       TEXT NOT NULL UNIQUE,
    username        TEXT NOT NULL,
    domain          TEXT NOT NULL,
    inbox_url       TEXT NOT NULL,
    shared_inbox    TEXT,
    public_key_pem  TEXT NOT NULL,
    public_key_id   TEXT NOT NULL,
    display_name    TEXT,
    avatar_url      TEXT,
    fetched_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (username, domain)
);
CREATE INDEX remote_actors_domain ON remote_actors (domain);

CREATE TABLE interactions (
    id           BIGSERIAL PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('like','boost')),
    actor_kind   TEXT NOT NULL CHECK (actor_kind IN ('local','remote')),
    actor_id     BIGINT NOT NULL,
    post_id      BIGINT NOT NULL REFERENCES posts(id),
    activity_id  TEXT NOT NULL UNIQUE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, actor_kind, actor_id, post_id)
);
CREATE INDEX interactions_post_kind ON interactions (post_id, kind);

CREATE TABLE federation_deliveries (
    id              BIGSERIAL PRIMARY KEY,
    activity_id     TEXT NOT NULL,
    activity_type   TEXT NOT NULL,
    actor_uri       TEXT NOT NULL,
    target_inbox    TEXT NOT NULL,
    body            BYTEA NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending','success','failed','dropped')),
    http_status     INT,
    error           TEXT,
    attempts        INT NOT NULL DEFAULT 0,
    next_retry_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_attempt_at TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX fd_pending ON federation_deliveries (next_retry_at, id) WHERE status = 'pending';
CREATE INDEX fd_activity ON federation_deliveries (activity_id);

-- Idempotency: dedupe incoming activities by id.
CREATE TABLE inbox_processed (
    activity_id  TEXT PRIMARY KEY,
    activity_type TEXT NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS inbox_processed;
DROP TABLE IF EXISTS federation_deliveries;
DROP TABLE IF EXISTS interactions;
DROP TABLE IF EXISTS remote_actors;
-- +goose StatementEnd
