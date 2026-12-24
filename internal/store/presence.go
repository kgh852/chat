package store

import (
	"context"
	"fmt"
	"time"
)

const (
	presenceTimeout = 45 * time.Second
	sweepBatch      = 1000
)

func (s *Store) Beat(ctx context.Context, sessionID string, userID int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO presence (session_id, user_id, heartbeat_at) VALUES ($1, $2, now())
		ON CONFLICT (session_id) DO UPDATE SET heartbeat_at = excluded.heartbeat_at`, sessionID, userID)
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

func (s *Store) Sweep(ctx context.Context, retention time.Duration) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM presence WHERE heartbeat_at < now() - $1::interval", presenceTimeout); err != nil {
		return fmt.Errorf("sweep presence: %w", err)
	}
	for {
		tag, err := s.pool.Exec(ctx, `DELETE FROM messages WHERE id IN (
			SELECT id FROM messages WHERE created_at < now() - $1::interval
				OR room_id IN (SELECT id FROM rooms WHERE deleted_at IS NOT NULL)
			ORDER BY id LIMIT $2 FOR UPDATE SKIP LOCKED)`,
			retention, sweepBatch)
		if err != nil {
			return fmt.Errorf("sweep messages: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return s.sweepRooms(ctx)
		}
	}
}

func (s *Store) sweepRooms(ctx context.Context) error {
	for _, sql := range []string{
		"DELETE FROM members m USING rooms r WHERE r.id = m.room_id AND r.deleted_at IS NOT NULL",
		`DELETE FROM rooms r WHERE deleted_at IS NOT NULL
			AND NOT EXISTS (SELECT FROM messages WHERE room_id = r.id) AND NOT EXISTS (SELECT FROM presence WHERE room_id = r.id)`,
	} {
		if _, err := s.pool.Exec(ctx, sql); err != nil {
			return fmt.Errorf("sweep rooms: %w", err)
		}
	}
	return nil
}
