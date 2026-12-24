-- +goose Up
CREATE TABLE nicknames (
    nickname text   NOT NULL CONSTRAINT nicknames_pkey PRIMARY KEY,
    user_id  bigint NOT NULL REFERENCES users (id)
);

INSERT INTO nicknames (nickname, user_id) SELECT lower(nickname), id FROM users;

-- +goose Down
DROP TABLE nicknames;
