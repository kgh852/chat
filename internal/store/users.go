package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const nicknameIndex = "users_nickname_key"

var ErrNicknameTaken = errors.New("nickname taken")

type User struct {
	ID          int64
	Fingerprint string
	Nickname    string
	Banned      bool
}

const userColumns = "id, fingerprint, nickname, banned_at IS NOT NULL"

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Fingerprint, &u.Nickname, &u.Banned)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) UserByFingerprint(ctx context.Context, fingerprint string) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE fingerprint = $1", fingerprint))
	if err != nil {
		return User{}, fmt.Errorf("find user: %w", err)
	}
	return u, nil
}

func (s *Store) CreateUser(ctx context.Context, fingerprint, nickname string) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx,
		"INSERT INTO users (fingerprint, nickname) VALUES ($1, $2) ON CONFLICT (fingerprint) DO NOTHING RETURNING "+userColumns,
		fingerprint, nickname))
	if errors.Is(err, ErrNotFound) {
		return s.UserByFingerprint(ctx, fingerprint)
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", nicknameError(err))
	}
	return u, nil
}

func (s *Store) RenameUser(ctx context.Context, id int64, nickname string) error {
	if _, err := s.pool.Exec(ctx, "UPDATE users SET nickname = $2 WHERE id = $1", id, nickname); err != nil {
		return fmt.Errorf("rename user: %w", nicknameError(err))
	}
	return nil
}

func nicknameError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == nicknameIndex {
		return ErrNicknameTaken
	}
	return err
}

func (s *Store) UserByNickname(ctx context.Context, nickname string) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, "SELECT "+userColumns+" FROM users WHERE lower(nickname) = lower($1)", nickname))
	if err != nil {
		return User{}, fmt.Errorf("find user: %w", err)
	}
	return u, nil
}

func (s *Store) SetBanned(ctx context.Context, id int64, banned bool) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE users SET banned_at = CASE WHEN $2 THEN now() END WHERE id = $1", id, banned)
		if err != nil || !banned {
			return err
		}
		return notify(ctx, tx, Notice{Kind: NoticeBanned, User: id})
	})
	if err != nil {
		return fmt.Errorf("set ban: %w", err)
	}
	return nil
}
