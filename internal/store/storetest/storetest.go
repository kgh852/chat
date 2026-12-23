package storetest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kgh852/chat/internal/store"
)

type Database struct {
	URL   string
	name  string
	admin string
}

func New(t *testing.T) Database {
	t.Helper()
	admin := os.Getenv("CHAT_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("CHAT_TEST_DATABASE_URL not set")
	}
	db := Database{name: "chat_test_" + strings.ToLower(rand.Text()[:10]), admin: admin}
	db.exec(t, "CREATE DATABASE "+db.name)
	t.Cleanup(func() { db.exec(t, "DROP DATABASE "+db.name+" WITH (FORCE)") })
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + db.name
	db.URL = u.String()
	return db
}

func (d Database) Open(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.Context(), d.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return st
}

func (d Database) Block(t *testing.T) {
	t.Helper()
	d.exec(t, "ALTER DATABASE "+d.name+" ALLOW_CONNECTIONS false")
	d.DropConnections(t)
}

func (d Database) Unblock(t *testing.T) {
	t.Helper()
	d.exec(t, "ALTER DATABASE "+d.name+" ALLOW_CONNECTIONS true")
}

func (d Database) DropConnections(t *testing.T) {
	t.Helper()
	d.exec(t, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", d.name)
}

func (d Database) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, d.admin)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}
