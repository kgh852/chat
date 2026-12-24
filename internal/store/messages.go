package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

const Channel = "chat"

var ErrAlreadySent = errors.New("already sent")

type Message struct {
	ID       int64
	RoomID   int64
	UserID   int64
	Nickname string
	Body     string
	At       time.Time
}

type Notice struct {
	Kind string    `json:"kind"`
	ID   int64     `json:"id,omitempty"`
	Room int64     `json:"room,omitempty"`
	User int64     `json:"user,omitempty"`
	Sent time.Time `json:"sent,omitzero"`
}

const (
	NoticeMessage = "message"
	NoticeGone    = "gone"
	NoticeRooms   = "rooms"
	NoticeBanned  = "banned"

	messageQuery = `SELECT m.id, m.room_id, m.user_id, u.nickname, m.body, m.created_at
		FROM messages m JOIN users u ON u.id = m.user_id
		WHERE m.deleted_at IS NULL AND `
)

func notify(ctx context.Context, tx pgx.Tx, n Notice) error {
	n.Sent = time.Now()
	payload, err := json.Marshal(n)
	if err != nil {
		return fmt.Errorf("encode notice: %w", err)
	}
	_, err = tx.Exec(ctx, "SELECT pg_notify($1, $2)", Channel, string(payload))
	return err
}

func (s *Store) InsertMessage(ctx context.Context, roomID, userID int64, key, body string) (Message, error) {
	m := Message{RoomID: roomID, UserID: userID, Body: body}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id *int64
		var at *time.Time
		var member, alone bool
		err := tx.QueryRow(ctx, `WITH author AS (
				SELECT u.id, u.nickname, me.user_id IS NOT NULL AND r.id IS NOT NULL AS member,
					r.direct_a IS NOT NULL AND (SELECT count(*) FROM members WHERE room_id = r.id) < 2 AS alone
				FROM users u
				LEFT JOIN rooms r ON r.id = $1 AND r.deleted_at IS NULL
				LEFT JOIN members me ON me.room_id = r.id AND me.user_id = u.id
				WHERE u.id = $2 AND u.banned_at IS NULL),
			added AS (INSERT INTO messages (room_id, user_id, body, send_key)
				SELECT $1, id, $3, nullif($4, '') FROM author WHERE member AND NOT alone
				ON CONFLICT (user_id, send_key) DO NOTHING RETURNING id, created_at)
			SELECT added.id, added.created_at, author.nickname, member, alone FROM author LEFT JOIN added ON true`,
			roomID, userID, body, key).Scan(&id, &at, &m.Nickname, &member, &alone)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		switch {
		case err != nil:
			return err
		case !member:
			return ErrNotMember
		case alone:
			return ErrAlone
		case id == nil:
			return ErrAlreadySent
		}
		m.ID, m.At = *id, *at
		return notify(ctx, tx, Notice{Kind: NoticeMessage, ID: m.ID, Room: roomID, User: userID})
	})
	if err != nil {
		return Message{}, fmt.Errorf("insert message: %w", err)
	}
	return m, nil
}

func (s *Store) Message(ctx context.Context, id int64) (Message, error) {
	found, err := s.messages(ctx, messageQuery+"m.id = $1", id)
	if err != nil {
		return Message{}, err
	}
	if len(found) == 0 {
		return Message{}, ErrNotFound
	}
	return found[0], nil
}

func (s *Store) MessagesBefore(ctx context.Context, userID, roomID, beforeID int64, limit int) ([]Message, error) {
	page, err := s.messages(ctx,
		messageQuery+`m.room_id = $1 AND ($2 = 0 OR m.id < $2) AND EXISTS (SELECT FROM members me JOIN rooms r ON r.id = me.room_id
			WHERE me.room_id = $1 AND me.user_id = $4 AND r.deleted_at IS NULL) ORDER BY m.id DESC LIMIT $3`, roomID, beforeID, limit, userID)
	slices.Reverse(page)
	return page, err
}

func (s *Store) Members(ctx context.Context, roomID int64) ([]int64, error) {
	rows, err := s.pool.Query(ctx, "SELECT user_id FROM members WHERE room_id = $1", roomID)
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	members, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, fmt.Errorf("list members: %w", err)
	}
	return members, nil
}

func (s *Store) messages(ctx context.Context, query string, args ...any) ([]Message, error) {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Message])
	if err != nil {
		return nil, fmt.Errorf("read messages: %w", err)
	}
	return found, nil
}

func (s *Store) DeleteLast(ctx context.Context, roomID, userID int64, count int) (int64, error) {
	var deleted int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE messages SET body = '', deleted_at = now() WHERE id IN (
			SELECT id FROM messages WHERE room_id = $1 AND user_id = $2 AND deleted_at IS NULL ORDER BY id DESC LIMIT $3)`,
			roomID, userID, count)
		if err != nil {
			return err
		}
		deleted = tag.RowsAffected()
		return notify(ctx, tx, Notice{Kind: NoticeGone, Room: roomID})
	})
	if err != nil {
		return 0, fmt.Errorf("delete messages: %w", err)
	}
	return deleted, nil
}
