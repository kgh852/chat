package chat_test

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/store"
)

func (f fixture) newRoom(t *testing.T, a chat.Account, name string) (int64, string) {
	t.Helper()
	id, code, err := f.CreateRoom(t.Context(), a, name)
	if err != nil {
		t.Fatal(err)
	}
	return id, code
}

func TestRoomName(t *testing.T) {
	f := setup(t)
	mina := f.join(t, 1, "mina")
	for _, name := range []string{"", "  ", "\u3164", "\x1b\x07", strings.Repeat("가", 21)} {
		if _, _, err := f.CreateRoom(t.Context(), mina, name); !errors.Is(err, chat.ErrRoomName) {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"우리 방", "우리 방", " \x1b[31mdev ", strings.Repeat("가", 20)} {
		f.newRoom(t, mina, name)
	}
	rooms, err := f.Rooms(t.Context(), mina)
	if err != nil || len(rooms) != 4 || rooms[0].Name != "우리 방" || rooms[2].Name != "[31mdev" {
		t.Errorf("rooms = %+v, %v", rooms, err)
	}
}

func TestCodeIsEasyToType(t *testing.T) {
	f := setup(t)
	room, code := f.newRoom(t, f.join(t, 1, "mina"), "dev")
	if !regexp.MustCompile(`^[2-9A-HJ-NP-Z]{4}-[2-9A-HJ-NP-Z]{4}-[2-9A-HJ-NP-Z]{2}$`).MatchString(code) {
		t.Fatalf("code = %q", code)
	}
	for i, typed := range []string{code, strings.ToLower(code), " " + strings.ReplaceAll(code, "-", "") + " ", strings.ReplaceAll(code, "-", " ")} {
		if id, err := f.JoinRoom(t.Context(), f.join(t, 10+i, fmt.Sprintf("jun%d", i)), typed); err != nil || id != room {
			t.Errorf("%q: %d, %v", typed, id, err)
		}
	}
}

func TestGuessingCodesIsSlow(t *testing.T) {
	f := setup(t)
	mina, jun := f.join(t, 1, "mina"), f.join(t, 2, "jun")
	_, code := f.newRoom(t, mina, "dev")
	for range 9 {
		if _, err := f.JoinRoom(t.Context(), jun, "2222-2222-22"); !errors.Is(err, store.ErrBadCode) {
			t.Fatal(err)
		}
	}
	for range 3 {
		if _, err := f.JoinRoom(t.Context(), jun, code); err != nil {
			t.Fatalf("a right code counted as a guess: %v", err)
		}
	}
	if _, err := f.JoinRoom(t.Context(), jun, "2222-2222-22"); !errors.Is(err, store.ErrBadCode) {
		t.Fatal(err)
	}
	if _, err := f.JoinRoom(t.Context(), jun, code); !errors.Is(err, chat.ErrTooManyTries) {
		t.Errorf("after ten guesses: %v", err)
	}
	f.clock.Advance(10 * time.Minute)
	if _, err := f.JoinRoom(t.Context(), jun, code); err != nil {
		t.Errorf("later: %v", err)
	}
}

func TestMakingRoomsIsLimited(t *testing.T) {
	f := setup(t)
	mina := f.join(t, 1, "mina")
	for range 20 {
		id, _ := f.newRoom(t, mina, "dev")
		if err := f.CloseRoom(t.Context(), mina, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.CreateRoom(t.Context(), mina, "dev"); !errors.Is(err, chat.ErrMakingFast) {
		t.Errorf("21st room in an hour: %v", err)
	}
}

func TestOwnerCommands(t *testing.T) {
	f := setup(t)
	mina, jun := f.join(t, 1, "mina"), f.join(t, 2, "jun")
	room, code := f.newRoom(t, mina, "dev")
	if _, err := f.JoinRoom(t.Context(), jun, code); err != nil {
		t.Fatal(err)
	}
	for name, act := range map[string]func() error{
		"invite": func() error { _, err := f.InviteCode(t.Context(), jun, room); return err },
		"renew":  func() error { _, err := f.RenewCode(t.Context(), jun, room); return err },
		"kick":   func() error { _, err := f.Kick(t.Context(), jun, room, "mina"); return err },
		"close":  func() error { return f.CloseRoom(t.Context(), jun, room) },
		"delete": func() error { return f.DeleteLast(t.Context(), jun, room, "mina", 1) },
	} {
		if err := act(); !errors.Is(err, store.ErrNotOwner) {
			t.Errorf("%s by a member: %v", name, err)
		}
	}
	if shown, err := f.InviteCode(t.Context(), mina, room); err != nil || shown != code {
		t.Errorf("code %q, want %q, %v", shown, code, err)
	}
	fresh, err := f.Kick(t.Context(), mina, room, "JUN")
	if err != nil || fresh == code {
		t.Errorf("kick: %q, %v", fresh, err)
	}
	if err := f.Send(t.Context(), jun, room, "", "hi"); !errors.Is(err, store.ErrNotMember) {
		t.Errorf("writing after the kick: %v", err)
	}
	if page, err := f.History(t.Context(), jun, room, 0); err != nil || len(page) != 0 {
		t.Errorf("reading after the kick: %+v, %v", page, err)
	}
}

func TestDirectChatNeedsASharedRoom(t *testing.T) {
	f := setup(t)
	mina, jun := f.join(t, 1, "mina"), f.join(t, 2, "jun")
	_, code := f.newRoom(t, mina, "dev")
	for _, name := range []string{"jun", "nobody", "mina"} {
		if _, err := f.OpenDirect(t.Context(), mina, name); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.JoinRoom(t.Context(), jun, code); err != nil {
		t.Fatal(err)
	}
	id, err := f.OpenDirect(t.Context(), mina, "Jun")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Send(t.Context(), mina, id, "", "psst"); err != nil {
		t.Error(err)
	}
}

func TestUpgradedRoomGetsACode(t *testing.T) {
	f := setup(t)
	mina := f.join(t, 1, "mina")
	room, _ := f.newRoom(t, mina, "dev")
	f.db.Exec(t, "UPDATE rooms SET invite_code = NULL")
	first, err := f.InviteCode(t.Context(), mina, room)
	if err != nil || first == "" {
		t.Fatalf("code %q, %v", first, err)
	}
	if again, err := f.InviteCode(t.Context(), mina, room); err != nil || again != first {
		t.Errorf("code changed from %q to %q, %v", first, again, err)
	}
}

func TestGuestHasNoRooms(t *testing.T) {
	f := setup(t)
	guest := chat.Account{Guest: true}
	if _, _, err := f.CreateRoom(t.Context(), guest, "dev"); !errors.Is(err, chat.ErrReadOnly) {
		t.Errorf("create: %v", err)
	}
	if _, err := f.JoinRoom(t.Context(), guest, "2222-2222-22"); !errors.Is(err, chat.ErrReadOnly) {
		t.Errorf("join: %v", err)
	}
	if rooms, err := f.Rooms(t.Context(), guest); err != nil || len(rooms) != 0 {
		t.Errorf("rooms = %+v, %v", rooms, err)
	}
}
