package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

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
