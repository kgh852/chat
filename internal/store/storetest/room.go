package storetest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/migrations"
)

const LobbyID = 1

func (d Database) Lobby(t *testing.T) {
	t.Helper()
	d.Exec(t, "UPDATE rooms SET deleted_at = NULL, invite_code = 'LOBBYLOBBY' WHERE id = 1")
}

func (d Database) Join(t *testing.T, roomID, userID int64) {
	t.Helper()
	d.Exec(t, "INSERT INTO members (room_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", roomID, userID)
}

func (d Database) Exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	conn := d.connect(t)
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (d Database) Count(t *testing.T, sql string) int {
	t.Helper()
	conn := d.connect(t)
	defer func() { _ = conn.Close(context.Background()) }()
	var n int
	if err := conn.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (d Database) connect(t *testing.T) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), d.URL)
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func (d Database) OpenAt(t *testing.T, version int64) *store.Store {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), d.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), d.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}
