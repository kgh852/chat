-- +goose Up
CREATE TABLE presence (
    session_id   text PRIMARY KEY,
    user_id      bigint      NOT NULL REFERENCES users (id),
    room_id      bigint      NOT NULL REFERENCES rooms (id),
    heartbeat_at timestamptz NOT NULL
);

CREATE INDEX presence_room_id_idx ON presence (room_id);

-- +goose Down
DROP TABLE presence;
