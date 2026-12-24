package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrRoomExists = errors.New("room exists")

type Room struct {
	ID   int64
	Name string
}

func (s *Store) Rooms(ctx context.Context) ([]Room, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name FROM rooms ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("list rooms: %w", err)
	}
	rooms, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Room])
	if err != nil {
		return nil, fmt.Errorf("list rooms: %w", err)
	}
	return rooms, nil
}

func (s *Store) CreateRoom(ctx context.Context, name string, createdBy int64) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO rooms (name, created_by) VALUES ($1, $2)", name, createdBy); err != nil {
			return err
		}
		return notify(ctx, tx, Notice{Kind: NoticeRooms})
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "rooms_name_key" {
		return ErrRoomExists
	}
	if err != nil {
		return fmt.Errorf("create room: %w", err)
	}
	return nil
}
