package store_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/store/storetest"
)

func TestMigrateTwoPodsAtOnce(t *testing.T) {
	db := storetest.New(t)
	var wg sync.WaitGroup
	for range 2 {
		st, err := store.Open(t.Context(), db.URL)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		wg.Go(func() {
			if err := st.Migrate(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestUserRoundTrip(t *testing.T) {
	st := storetest.New(t).Open(t)
	if _, err := st.UserByFingerprint(t.Context(), "a"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	made, err := st.CreateUser(t.Context(), "a", "Mina")
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.UserByFingerprint(t.Context(), "a")
	if err != nil || got != made || got.Nickname != "Mina" || got.Banned {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestNicknameUniqueIgnoringCase(t *testing.T) {
	st := storetest.New(t).Open(t)
	if _, err := st.CreateUser(t.Context(), "a", "Mina"); err != nil {
		t.Fatal(err)
	}
	second, err := st.CreateUser(t.Context(), "b", "jun")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(t.Context(), "c", "mina"); !errors.Is(err, store.ErrNicknameTaken) {
		t.Errorf("create: %v", err)
	}
	if err := st.RenameUser(t.Context(), second.ID, "MINA"); !errors.Is(err, store.ErrNicknameTaken) {
		t.Errorf("rename: %v", err)
	}
}

func TestPing(t *testing.T) {
	db := storetest.New(t)
	st := db.Open(t)
	if err := st.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	db.Block(t)
	if st.Ping(t.Context()) == nil {
		t.Error("ping succeeded without a database")
	}
}
