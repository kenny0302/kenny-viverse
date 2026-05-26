-- +goose Up
-- +goose StatementBegin
CREATE TABLE posts (
    id            BIGSERIAL PRIMARY KEY,
    activity_id   TEXT NOT NULL UNIQUE,
    origin        TEXT NOT NULL CHECK (origin IN ('local','remote')),
    actor_kind    TEXT NOT NULL CHECK (actor_kind IN ('local','remote')),
    actor_id      BIGINT NOT NULL,
    content       TEXT NOT NULL,
    visibility    TEXT NOT NULL DEFAULT 'public'
                  CHECK (visibility IN ('public','unlisted','followers')),
    reply_to_id   BIGINT REFERENCES posts(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at    TIMESTAMPTZ
);
CREATE INDEX posts_actor_created ON posts (actor_kind, actor_id, created_at DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX posts_reply_to ON posts (reply_to_id) WHERE reply_to_id IS NOT NULL;
CREATE INDEX posts_public_created ON posts (created_at DESC)
    WHERE deleted_at IS NULL AND visibility = 'public' AND origin = 'local';

CREATE TABLE outbox (
    id             BIGSERIAL PRIMARY KEY,
    event_type     TEXT NOT NULL,
    payload        JSONB NOT NULL,
    status         TEXT NOT NULL DEFAULT 'pending'
                   CHECK (status IN ('pending','published','failed')),
    attempts       INT NOT NULL DEFAULT 0,
    next_retry_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error     TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at   TIMESTAMPTZ
);
CREATE INDEX outbox_pending ON outbox (next_retry_at, id)
    WHERE status = 'pending';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS outbox;
DROP TABLE IF EXISTS posts;
-- +goose StatementEnd
