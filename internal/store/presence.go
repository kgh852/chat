package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	presenceTimeout = 45 * time.Second
	sweepBatch      = 1000
)

func (s *Store) Beat(ctx context.Context, sessionID string, userID, roomID int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO presence (session_id, user_id, room_id, heartbeat_at) VALUES ($1, $2, $3, now())
		ON CONFLICT (session_id) DO UPDATE SET room_id = excluded.room_id, heartbeat_at = excluded.heartbeat_at`,
		sessionID, userID, roomID)
	if err != nil {
		return fmt.Errorf("heartbeat: %w", err)
	}
	return nil
}

func (s *Store) Leave(ctx context.Context, sessionID string) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM presence WHERE session_id = $1", sessionID); err != nil {
		return fmt.Errorf("leave: %w", err)
	}
	return nil
}

func (s *Store) Online(ctx context.Context, roomID int64) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.nickname FROM users u WHERE EXISTS (
			SELECT FROM presence p WHERE p.user_id = u.id AND p.room_id = $1 AND p.heartbeat_at > now() - $2::interval)
		ORDER BY lower(u.nickname)`, roomID, presenceTimeout)
	if err != nil {
		return nil, fmt.Errorf("list online: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list online: %w", err)
	}
	return names, nil
}

func (s *Store) Sweep(ctx context.Context, retention time.Duration) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM presence WHERE heartbeat_at < now() - $1::interval", presenceTimeout); err != nil {
		return fmt.Errorf("sweep presence: %w", err)
	}
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM messages WHERE id IN (
			SELECT id FROM messages WHERE created_at < now() - $1::interval ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)`,
			retention, sweepBatch)
		if err != nil {
			return fmt.Errorf("sweep messages: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
	}
}
