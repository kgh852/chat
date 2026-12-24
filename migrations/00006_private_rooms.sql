-- +goose Up
ALTER TABLE rooms DROP CONSTRAINT rooms_name_key;
ALTER TABLE rooms
    ADD COLUMN invite_code text CONSTRAINT rooms_invite_code_key UNIQUE,
    ADD COLUMN direct_a    bigint REFERENCES users (id),
    ADD COLUMN direct_b    bigint REFERENCES users (id),
    ADD COLUMN deleted_at  timestamptz,
    ADD CONSTRAINT rooms_direct_key UNIQUE (direct_a, direct_b),
    ADD CONSTRAINT rooms_direct_order CHECK (direct_a < direct_b);

CREATE TABLE members (
    room_id      bigint      NOT NULL REFERENCES rooms (id),
    user_id      bigint      NOT NULL REFERENCES users (id),
    joined_at    timestamptz NOT NULL DEFAULT now(),
    last_read_id bigint      NOT NULL DEFAULT 0,
    PRIMARY KEY (room_id, user_id)
);

CREATE INDEX members_user_id_idx ON members (user_id);

INSERT INTO members (room_id, user_id, joined_at, last_read_id)
SELECT m.room_id, m.user_id, min(m.created_at), (SELECT max(id) FROM messages WHERE room_id = m.room_id)
FROM messages m GROUP BY m.room_id, m.user_id;

UPDATE rooms r SET created_by = (
    SELECT user_id FROM members WHERE room_id = r.id ORDER BY user_id = r.created_by DESC NULLS LAST, joined_at, user_id LIMIT 1);
UPDATE rooms SET deleted_at = now() WHERE created_by IS NULL;

ALTER TABLE presence ALTER COLUMN room_id DROP NOT NULL;
CREATE INDEX presence_user_id_idx ON presence (user_id);

-- +goose Down
DROP INDEX presence_user_id_idx;
DELETE FROM presence;
ALTER TABLE presence ALTER COLUMN room_id SET NOT NULL;
DROP TABLE members;
ALTER TABLE rooms
    DROP CONSTRAINT rooms_direct_order,
    DROP CONSTRAINT rooms_direct_key,
    DROP COLUMN deleted_at,
    DROP COLUMN direct_b,
    DROP COLUMN direct_a,
    DROP COLUMN invite_code;
ALTER TABLE rooms ADD CONSTRAINT rooms_name_key UNIQUE (name);
