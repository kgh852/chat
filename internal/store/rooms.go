package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const (
	MaxOwned   = 5
	MaxJoined  = 20
	MaxMembers = 50
	MaxDirect  = 50
	MaxUnread  = 100
)

var (
	ErrNotMember      = errors.New("not a member")
	ErrNotOwner       = errors.New("not the owner")
	ErrAlone          = errors.New("the other person left")
	ErrBadCode        = errors.New("no such invite code")
	ErrRoomFull       = errors.New("room full")
	ErrTooManyRooms   = errors.New("too many rooms")
	ErrTooManyDirects = errors.New("too many direct chats")
)

type Room struct {
	ID      int64
	Name    string
	OwnerID int64
	Owner   string
	Direct  bool
	Unread  int
}

type Person struct {
	Nickname string
	Online   bool
}

func (s *Store) Rooms(ctx context.Context, userID int64) ([]Room, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, coalesce(peer.nickname, r.name), coalesce(r.created_by, 0), coalesce(owner.nickname, ''),
			r.direct_a IS NOT NULL, (SELECT count(*) FROM (
				SELECT FROM messages m WHERE m.room_id = r.id AND m.id > me.last_read_id
					AND m.user_id <> me.user_id AND m.deleted_at IS NULL LIMIT $2) unread)
		FROM members me
		JOIN rooms r ON r.id = me.room_id AND r.deleted_at IS NULL
		LEFT JOIN users owner ON owner.id = r.created_by
		LEFT JOIN users peer ON peer.id = CASE me.user_id WHEN r.direct_a THEN r.direct_b ELSE r.direct_a END
		WHERE me.user_id = $1
		ORDER BY r.direct_a IS NOT NULL, r.id`, userID, MaxUnread)
	if err != nil {
		return nil, fmt.Errorf("list rooms: %w", err)
	}
	rooms, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Room])
	if err != nil {
		return nil, fmt.Errorf("list rooms: %w", err)
	}
	return rooms, nil
}

func (s *Store) CreateRoom(ctx context.Context, userID int64, name, code string) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		var owned int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM rooms WHERE created_by = $1 AND deleted_at IS NULL", userID).Scan(&owned); err != nil {
			return err
		}
		if owned >= MaxOwned {
			return ErrTooManyRooms
		}
		if err := checkJoined(ctx, tx, userID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "INSERT INTO rooms (name, created_by, invite_code) VALUES ($1, $2, $3) RETURNING id",
			name, userID, code).Scan(&id); err != nil {
			return err
		}
		return addMember(ctx, tx, id, userID)
	})
	if err != nil {
		return 0, fmt.Errorf("create room: %w", err)
	}
	return id, nil
}

func (s *Store) JoinRoom(ctx context.Context, userID int64, code string) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, "SELECT id FROM rooms WHERE invite_code = $1 AND deleted_at IS NULL FOR NO KEY UPDATE", code).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBadCode
		}
		if err != nil {
			return err
		}
		var members int
		var already bool
		if err := tx.QueryRow(ctx, "SELECT count(*), coalesce(bool_or(user_id = $2), false) FROM members WHERE room_id = $1",
			id, userID).Scan(&members, &already); err != nil || already {
			return err
		}
		if members >= MaxMembers {
			return ErrRoomFull
		}
		if err := checkJoined(ctx, tx, userID); err != nil {
			return err
		}
		return addMember(ctx, tx, id, userID)
	})
	if err != nil {
		return 0, fmt.Errorf("join room: %w", err)
	}
	return id, nil
}

func (s *Store) OpenDirect(ctx context.Context, userID, otherID int64) (int64, error) {
	var id int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockUser(ctx, tx, userID); err != nil {
			return err
		}
		var met bool
		var chats int
		if err := tx.QueryRow(ctx, `SELECT
			$1::bigint <> $2::bigint AND EXISTS (SELECT FROM members mine JOIN members theirs USING (room_id) JOIN rooms r ON r.id = room_id
				WHERE mine.user_id = $1 AND theirs.user_id = $2 AND r.direct_a IS NULL AND r.deleted_at IS NULL),
			(SELECT count(*) FROM members m JOIN rooms r ON r.id = m.room_id
				WHERE m.user_id = $1 AND r.direct_a IS NOT NULL AND $2 NOT IN (r.direct_a, r.direct_b))`,
			userID, otherID).Scan(&met, &chats); err != nil {
			return err
		}
		if !met {
			return ErrNotFound
		}
		if chats >= MaxDirect {
			return ErrTooManyDirects
		}
		if err := tx.QueryRow(ctx, `INSERT INTO rooms (name, direct_a, direct_b) VALUES ('', least($1::bigint, $2), greatest($1::bigint, $2))
			ON CONFLICT (direct_a, direct_b) DO UPDATE SET name = '' RETURNING id`, userID, otherID).Scan(&id); err != nil {
			return err
		}
		if err := addMember(ctx, tx, id, userID); err != nil {
			return err
		}
		return addMember(ctx, tx, id, otherID)
	})
	if err != nil {
		return 0, fmt.Errorf("open direct chat: %w", err)
	}
	return id, nil
}

func lockUser(ctx context.Context, tx pgx.Tx, userID int64) error {
	tag, err := tx.Exec(ctx, "SELECT FROM users WHERE id = $1 AND banned_at IS NULL FOR NO KEY UPDATE", userID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotMember
	}
	return err
}

func checkJoined(ctx context.Context, tx pgx.Tx, userID int64) error {
	var joined int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM members m JOIN rooms r ON r.id = m.room_id
		WHERE m.user_id = $1 AND r.direct_a IS NULL AND r.deleted_at IS NULL`, userID).Scan(&joined)
	if err == nil && joined >= MaxJoined {
		return ErrTooManyRooms
	}
	return err
}

func addMember(ctx context.Context, tx pgx.Tx, roomID, userID int64) error {
	tag, err := tx.Exec(ctx, `INSERT INTO members (room_id, user_id, last_read_id)
		SELECT $1, $2, coalesce(max(id), 0) FROM messages WHERE room_id = $1 ON CONFLICT DO NOTHING`, roomID, userID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return notify(ctx, tx, Notice{Kind: NoticeRooms, User: userID})
}

func (s *Store) LeaveRoom(ctx context.Context, userID, roomID int64) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var ownerID int64
		err := tx.QueryRow(ctx, "SELECT coalesce(created_by, 0) FROM rooms WHERE id = $1 AND deleted_at IS NULL FOR NO KEY UPDATE",
			roomID).Scan(&ownerID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotMember
		}
		if err != nil {
			return err
		}
		if err := removeMember(ctx, tx, roomID, userID); err != nil {
			return err
		}
		var next int64
		err = tx.QueryRow(ctx, "SELECT user_id FROM members WHERE room_id = $1 ORDER BY joined_at, user_id LIMIT 1", roomID).Scan(&next)
		if errors.Is(err, pgx.ErrNoRows) {
			return closeRoom(ctx, tx, roomID)
		}
		if err != nil || ownerID != userID {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE rooms SET created_by = $2 WHERE id = $1", roomID, next); err != nil {
			return err
		}
		return notify(ctx, tx, Notice{Kind: NoticeRooms, User: next})
	})
	if err != nil {
		return fmt.Errorf("leave room: %w", err)
	}
	return nil
}

func removeMember(ctx context.Context, tx pgx.Tx, roomID, userID int64) error {
	tag, err := tx.Exec(ctx, "DELETE FROM members WHERE room_id = $1 AND user_id = $2", roomID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotMember
	}
	return notify(ctx, tx, Notice{Kind: NoticeRooms, User: userID})
}

func closeRoom(ctx context.Context, tx pgx.Tx, roomID int64) error {
	_, err := tx.Exec(ctx, `UPDATE rooms SET deleted_at = now(), invite_code = NULL, direct_a = NULL, direct_b = NULL
		WHERE id = $1`, roomID)
	return err
}

func (s *Store) asOwner(ctx context.Context, userID, roomID int64, act func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "SELECT FROM rooms WHERE id = $1 AND created_by = $2 AND deleted_at IS NULL FOR NO KEY UPDATE",
			roomID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotOwner
		}
		return act(tx)
	})
}

func (s *Store) Kick(ctx context.Context, ownerID, roomID, userID int64, newCode string) error {
	err := s.asOwner(ctx, ownerID, roomID, func(tx pgx.Tx) error {
		if ownerID == userID {
			return ErrNotFound
		}
		err := removeMember(ctx, tx, roomID, userID)
		if errors.Is(err, ErrNotMember) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return setCode(ctx, tx, roomID, newCode)
	})
	if err != nil {
		return fmt.Errorf("kick: %w", err)
	}
	return nil
}

func setCode(ctx context.Context, tx pgx.Tx, roomID int64, code string) error {
	_, err := tx.Exec(ctx, "UPDATE rooms SET invite_code = $2 WHERE id = $1", roomID, code)
	return err
}

func (s *Store) RenewCode(ctx context.Context, ownerID, roomID int64, code string) error {
	err := s.asOwner(ctx, ownerID, roomID, func(tx pgx.Tx) error { return setCode(ctx, tx, roomID, code) })
	if err != nil {
		return fmt.Errorf("renew code: %w", err)
	}
	return nil
}

func (s *Store) InviteCode(ctx context.Context, ownerID, roomID int64) (string, error) {
	var code string
	err := s.pool.QueryRow(ctx, "SELECT coalesce(invite_code, '') FROM rooms WHERE id = $1 AND created_by = $2 AND deleted_at IS NULL",
		roomID, ownerID).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotOwner
	}
	if err != nil {
		return "", fmt.Errorf("invite code: %w", err)
	}
	return code, nil
}

func (s *Store) CloseRoom(ctx context.Context, ownerID, roomID int64) error {
	err := s.asOwner(ctx, ownerID, roomID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT user_id FROM members WHERE room_id = $1", roomID)
		if err != nil {
			return err
		}
		members, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for _, member := range members {
			if err := notify(ctx, tx, Notice{Kind: NoticeRooms, User: member}); err != nil {
				return err
			}
		}
		return closeRoom(ctx, tx, roomID)
	})
	if err != nil {
		return fmt.Errorf("close room: %w", err)
	}
	return nil
}

func (s *Store) MarkRead(ctx context.Context, userID, roomID, messageID int64) error {
	_, err := s.pool.Exec(ctx, "UPDATE members SET last_read_id = $3 WHERE user_id = $1 AND room_id = $2 AND last_read_id < $3",
		userID, roomID, messageID)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	return nil
}

func (s *Store) MayModerate(ctx context.Context, userID, roomID int64, admin bool) (bool, error) {
	var may bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM members m JOIN rooms r ON r.id = m.room_id
		WHERE m.user_id = $1 AND r.id = $2 AND r.deleted_at IS NULL AND ($3 OR r.created_by = $1))`,
		userID, roomID, admin).Scan(&may)
	if err != nil {
		return false, fmt.Errorf("check rights: %w", err)
	}
	return may, nil
}

func (s *Store) People(ctx context.Context, userID, roomID int64) ([]Person, error) {
	rows, err := s.pool.Query(ctx, `SELECT nickname, online FROM (
			SELECT u.nickname, EXISTS (SELECT FROM presence p
				WHERE p.user_id = u.id AND p.heartbeat_at > now() - $3::interval) AS online
			FROM members m JOIN users u ON u.id = m.user_id JOIN rooms r ON r.id = m.room_id AND r.deleted_at IS NULL
			WHERE m.room_id = $1 AND EXISTS (SELECT FROM members me WHERE me.room_id = $1 AND me.user_id = $2)) people
		ORDER BY online DESC, lower(nickname)`, roomID, userID, presenceTimeout)
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Person])
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	return people, nil
}
