package store_test

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/store/storetest"
)

func online(t *testing.T, st *store.Store, room int64, want ...string) {
	t.Helper()
	got, err := st.Online(t.Context(), room)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("online = %v, want %v (%v)", got, want, err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOneKeyTwoWindows(t *testing.T) {
	st := storetest.New(t).Open(t)
	user, err := st.CreateUser(t.Context(), "a", "mina")
	must(t, err)
	must(t, st.Beat(t.Context(), "first", user.ID, 1))
	must(t, st.Beat(t.Context(), "second", user.ID, 1))
	must(t, st.Beat(t.Context(), "second", user.ID, 1))
	online(t, st, 1, "mina")
	must(t, st.Leave(t.Context(), "first"))
	online(t, st, 1, "mina")
	must(t, st.Leave(t.Context(), "second"))
	online(t, st, 1)
}

func TestCrashedPodLeavesNoGhost(t *testing.T) {
	db := storetest.New(t)
	st := db.Open(t)
	user, err := st.CreateUser(t.Context(), "a", "mina")
	must(t, err)
	must(t, st.Beat(t.Context(), "old", user.ID, 1))
	execute(t, db, "UPDATE presence SET heartbeat_at = now() - interval '46 seconds'")
	online(t, st, 1)
}

func execute(t *testing.T, db storetest.Database, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), db.URL)
	must(t, err)
	defer func() { _ = conn.Close(t.Context()) }()
	_, err = conn.Exec(t.Context(), sql)
	must(t, err)
}

func TestSweep(t *testing.T) {
	db := storetest.New(t)
	st := db.Open(t)
	user, err := st.CreateUser(t.Context(), "a", "mina")
	must(t, err)
	execute(t, db, "INSERT INTO messages (room_id, user_id, body, created_at) SELECT 1, 1, 'old', now() - interval '31 days' FROM generate_series(1, 2500)")
	kept, err := st.InsertMessage(t.Context(), 1, user.ID, "", "new")
	must(t, err)
	must(t, st.Beat(t.Context(), "stale", user.ID, 1))
	execute(t, db, "UPDATE presence SET heartbeat_at = now() - interval '1 hour'")
	must(t, st.Beat(t.Context(), "live", user.ID, 1))

	results := make(chan error, 2)
	for range 2 {
		go func() { results <- st.Sweep(t.Context(), 30*24*time.Hour) }()
	}
	must(t, <-results)
	must(t, <-results)

	left, err := st.MessagesBefore(t.Context(), 1, 0, 10)
	must(t, err)
	if len(left) != 1 || left[0].ID != kept.ID {
		t.Errorf("left = %+v", left)
	}
	conn, err := pgx.Connect(t.Context(), db.URL)
	must(t, err)
	defer func() { _ = conn.Close(t.Context()) }()
	var sessions int
	must(t, conn.QueryRow(t.Context(), "SELECT count(*) FROM presence").Scan(&sessions))
	if sessions != 1 {
		t.Errorf("%d presence rows", sessions)
	}
}
