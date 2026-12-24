package store_test

import (
	"testing"
	"time"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/store/storetest"
)

func online(t *testing.T, st *store.Store, viewer int64, want bool) {
	t.Helper()
	people, err := st.People(t.Context(), viewer, storetest.LobbyID)
	if err != nil || len(people) != 1 || people[0].Online != want {
		t.Errorf("people = %+v, want online %v (%v)", people, want, err)
	}
}

func resident(t *testing.T, db storetest.Database, st *store.Store) store.User {
	t.Helper()
	user, err := st.CreateUser(t.Context(), "a", "mina")
	must(t, err)
	db.Lobby(t)
	db.Join(t, storetest.LobbyID, user.ID)
	return user
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestOneKeyTwoWindows(t *testing.T) {
	db := storetest.New(t)
	st := db.Open(t)
	user := resident(t, db, st)
	must(t, st.Beat(t.Context(), "first", user.ID))
	must(t, st.Beat(t.Context(), "second", user.ID))
	must(t, st.Beat(t.Context(), "second", user.ID))
	online(t, st, user.ID, true)
	must(t, st.Leave(t.Context(), "first"))
	online(t, st, user.ID, true)
	must(t, st.Leave(t.Context(), "second"))
	online(t, st, user.ID, false)
}

func TestCrashedPodLeavesNoGhost(t *testing.T) {
	db := storetest.New(t)
	st := db.Open(t)
	user := resident(t, db, st)
	must(t, st.Beat(t.Context(), "old", user.ID))
	db.Exec(t, "UPDATE presence SET heartbeat_at = now() - interval '46 seconds'")
	online(t, st, user.ID, false)
}

func TestSweep(t *testing.T) {
	db := storetest.New(t)
	st := db.Open(t)
	user := resident(t, db, st)
	db.Exec(t, "INSERT INTO messages (room_id, user_id, body, created_at) SELECT 1, 1, 'old', now() - interval '31 days' FROM generate_series(1, 2500)")
	kept, err := st.InsertMessage(t.Context(), 1, user.ID, "", "new")
	must(t, err)
	must(t, st.Beat(t.Context(), "stale", user.ID))
	db.Exec(t, "UPDATE presence SET heartbeat_at = now() - interval '1 hour'")
	must(t, st.Beat(t.Context(), "live", user.ID))

	results := make(chan error, 2)
	for range 2 {
		go func() { results <- st.Sweep(t.Context(), 30*24*time.Hour) }()
	}
	must(t, <-results)
	must(t, <-results)

	left, err := st.MessagesBefore(t.Context(), user.ID, 1, 0, 10)
	must(t, err)
	if len(left) != 1 || left[0].ID != kept.ID {
		t.Errorf("left = %+v", left)
	}
	sessions := db.Count(t, "SELECT count(*) FROM presence")
	if sessions != 1 {
		t.Errorf("%d presence rows", sessions)
	}
}
