package chat_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/store/storetest"
)

func (f fixture) join(t *testing.T, n int, nickname string) chat.Account {
	t.Helper()
	a, err := f.Register(t.Context(), person(n), nickname)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f fixture) resident(t *testing.T, n int, nickname string) chat.Account {
	t.Helper()
	a := f.join(t, n, nickname)
	f.db.Lobby(t)
	f.db.Join(t, storetest.LobbyID, a.UserID)
	return a
}

func TestSendRules(t *testing.T) {
	f := setup(t)
	room := int64(storetest.LobbyID)
	mina := f.resident(t, 1, "mina")

	if err := f.Send(t.Context(), chat.Account{Guest: true}, room, "", "hi"); !errors.Is(err, chat.ErrReadOnly) {
		t.Errorf("guest: %v", err)
	}
	for _, body := range []string{"", "  ", "\x1b\x07"} {
		if err := f.Send(t.Context(), mina, room, "", body); !errors.Is(err, chat.ErrEmpty) {
			t.Errorf("%q: %v", body, err)
		}
	}
	for i := range 5 {
		if err := f.Send(t.Context(), mina, room, "", strings.Repeat("한", 501)); err != nil {
			t.Fatalf("message %d: %v", i, err)
		}
	}
	if err := f.Send(t.Context(), mina, room, "", "hi"); !errors.Is(err, chat.ErrTooFast) {
		t.Errorf("sixth: %v", err)
	}
	f.clock.Advance(5 * time.Second)
	if err := f.Send(t.Context(), mina, room, "", "hi"); err != nil {
		t.Errorf("after a pause: %v", err)
	}
	history, err := f.History(t.Context(), mina, room, 0)
	if err != nil || len(history) != 6 {
		t.Fatalf("%d messages, %v", len(history), err)
	}
	if n := utf8.RuneCountInString(history[0].Body); n != 500 || history[0].Nickname != "mina" {
		t.Errorf("stored %d runes by %q", n, history[0].Nickname)
	}
}

func TestBannedCannotLoginOrSend(t *testing.T) {
	f := setup(t)
	mina := f.resident(t, 1, "mina")
	if err := f.store.SetBanned(t.Context(), mina.UserID, true); err != nil {
		t.Fatal(err)
	}
	if err := f.Send(t.Context(), mina, storetest.LobbyID, "", "hi"); !errors.Is(err, chat.ErrBanned) {
		t.Errorf("send: %v", err)
	}
	if _, err := f.Login(t.Context(), person(1)); !errors.Is(err, chat.ErrBanned) {
		t.Errorf("login: %v", err)
	}
	if _, err := f.Register(t.Context(), person(1), "again"); !errors.Is(err, chat.ErrBanned) {
		t.Errorf("register: %v", err)
	}
}

func TestHistoryPages(t *testing.T) {
	f := setup(t)
	room, mina := int64(storetest.LobbyID), f.resident(t, 1, "mina")
	for i := range 250 {
		if _, err := f.store.InsertMessage(t.Context(), room, mina.UserID, "", fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	next, before := 250, int64(0)
	for _, size := range []int{100, 100, 50, 0} {
		page, err := f.History(t.Context(), mina, room, before)
		if err != nil || len(page) != size {
			t.Fatalf("page of %d, want %d: %v", len(page), size, err)
		}
		for i := len(page) - 1; i >= 0; i-- {
			next--
			if page[i].Body != fmt.Sprint(next) {
				t.Fatalf("got %s, want %d", page[i].Body, next)
			}
		}
		if size > 0 {
			before = page[0].ID
		}
	}
}

func TestSendWhilePostgresIsDown(t *testing.T) {
	f := setup(t)
	room, mina := int64(storetest.LobbyID), f.resident(t, 1, "mina")
	f.db.Block(t)
	started := time.Now()
	if err := f.Send(t.Context(), mina, room, "", "lost"); err == nil {
		t.Error("sent without a database")
	}
	if took := time.Since(started); took > 3*time.Second {
		t.Errorf("took %v", took)
	}
	f.db.Unblock(t)
	deadline := time.Now().Add(10 * time.Second)
	for f.Send(t.Context(), mina, room, "", "back") != nil {
		if time.Now().After(deadline) {
			t.Fatal("never recovered")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestResendIsStoredOnce(t *testing.T) {
	f := setup(t)
	mina, jun := f.resident(t, 1, "mina"), f.resident(t, 2, "jun")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := f.Send(t.Context(), mina, 1, "key", "hello"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := f.Send(t.Context(), jun, 1, "key", "hello from jun"); err != nil {
		t.Fatal(err)
	}
	if got := bodies(t, f, jun); len(got) != 2 {
		t.Errorf("stored %q", got)
	}
	if err := f.store.SetBanned(t.Context(), mina.UserID, true); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Minute)
	if err := f.Send(t.Context(), mina, 1, "key", "hello"); !errors.Is(err, chat.ErrBanned) {
		t.Errorf("banned resend: %v", err)
	}
}

func TestInvisibleMessagesAreEmpty(t *testing.T) {
	f := setup(t)
	mina := f.resident(t, 1, "mina")
	for _, body := range []string{"\u3164", "\u2800 \u2800", "\u115f\u1160", "\u200d", "\ufe0f", "\u00a0"} {
		if err := f.Send(t.Context(), mina, 1, "", body); !errors.Is(err, chat.ErrEmpty) {
			t.Errorf("%+q: %v", body, err)
		}
	}
	for _, body := range []string{"ㅋ", ".", "👍🏽", "한\u3164글"} {
		if err := f.Send(t.Context(), mina, 1, "", body); err != nil {
			t.Errorf("%q: %v", body, err)
		}
	}
}
