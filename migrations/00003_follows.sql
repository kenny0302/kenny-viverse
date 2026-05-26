-- +goose Up
-- +goose StatementBegin
CREATE TABLE follows (
    id               BIGSERIAL PRIMARY KEY,
    follower_kind    TEXT NOT NULL CHECK (follower_kind IN ('local','remote')),
    follower_id      BIGINT NOT NULL,
    followee_kind   TEXT NOT NULL CHECK (followee_kind IN ('local','remote')),
    followee_id      BIGINT NOT NULL,
    state            TEXT NOT NULL DEFAULT 'pending'
                     CHECK (state IN ('pending','accepted')),
    activity_id      TEXT NOT NULL UNIQUE,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (follower_kind, follower_id, followee_kind, followee_id)
);
CREATE INDEX follows_followee_accepted
    ON follows (followee_kind, followee_id) WHERE state = 'accepted';
CREATE INDEX follows_follower_accepted
    ON follows (follower_kind, follower_id) WHERE state = 'accepted';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS follows;
-- +goose StatementEnd
