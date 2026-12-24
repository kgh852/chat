-- +goose Up
ALTER TABLE messages ADD COLUMN send_key text;
CREATE UNIQUE INDEX messages_send_key_idx ON messages (user_id, send_key);

-- +goose Down
DROP INDEX messages_send_key_idx;
ALTER TABLE messages DROP COLUMN send_key;
