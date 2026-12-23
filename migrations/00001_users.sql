-- +goose Up
CREATE TABLE users (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    fingerprint  text        NOT NULL CONSTRAINT users_fingerprint_key UNIQUE,
    nickname     text        NOT NULL,
    banned_at    timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX users_nickname_key ON users (lower(nickname));

-- +goose Down
DROP TABLE users;
