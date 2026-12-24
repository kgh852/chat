package chat_test

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/store"
)

func TestOnlyAdminModerates(t *testing.T) {
	f := setup(t)
	mina := f.join(t, 1, "mina")
	for _, who := range []chat.Account{mina, {Guest: true}} {
		for name, err := range map[string]error{
			"room":   f.CreateRoom(t.Context(), who, "dev"),
			"delete": f.DeleteLast(t.Context(), who, 1, "mina", 1),
			"ban":    f.Ban(t.Context(), who, "mina"),
			"unban":  f.Unban(t.Context(), who, "mina"),
		} {
			if !errors.Is(err, chat.ErrNotAdmin) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}

func bodies(t *testing.T, f fixture) []string {
	t.Helper()
	page, err := f.History(t.Context(), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, m := range page {
		all = append(all, m.Body)
	}
	return all
}

func TestDeleteLast(t *testing.T) {
	f := setup(t, person(1).Fingerprint)
	boss, mina, jun := f.join(t, 1, "boss"), f.join(t, 2, "mina"), f.join(t, 3, "jun")
	say := func(a chat.Account, body string, times int) {
		for range times {
			if _, err := f.store.InsertMessage(t.Context(), 1, a.UserID, "", body); err != nil {
				t.Fatal(err)
			}
		}
	}
	say(mina, "bad", 60)
	say(jun, "good", 1)
	if err := f.DeleteLast(t.Context(), boss, 1, "MINA", 0); err != nil {
		t.Fatal(err)
	}
	if n := len(bodies(t, f)); n != 60 {
		t.Errorf("%d left after deleting one", n)
	}
	if err := f.DeleteLast(t.Context(), boss, 1, "mina", 999); err != nil {
		t.Fatal(err)
	}
	if n := len(bodies(t, f)); n != 10 {
		t.Errorf("%d left after deleting fifty", n)
	}
	if err := f.DeleteLast(t.Context(), boss, 1, "nobody", 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown nickname: %v", err)
	}
	conn, err := pgx.Connect(t.Context(), f.db.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(t.Context()) }()
	var kept int
	if err := conn.QueryRow(t.Context(), "SELECT count(*) FROM messages WHERE body = 'bad'").Scan(&kept); err != nil || kept != 9 {
		t.Errorf("%d bodies still stored, %v", kept, err)
	}
}

func TestBan(t *testing.T) {
	f := setup(t, person(1).Fingerprint)
	boss := f.join(t, 1, "boss")
	f.join(t, 2, "mina")
	if err := f.Ban(t.Context(), boss, "Mina"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Login(t.Context(), person(2)); !errors.Is(err, chat.ErrBanned) {
		t.Errorf("login: %v", err)
	}
	if err := f.Unban(t.Context(), boss, "mina"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Login(t.Context(), person(2)); err != nil {
		t.Errorf("login after unban: %v", err)
	}
	if err := f.Ban(t.Context(), boss, "boss"); !errors.Is(err, chat.ErrAdminBan) {
		t.Errorf("banning an admin: %v", err)
	}
	if err := f.Ban(t.Context(), boss, "nobody"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown nickname: %v", err)
	}
}

func TestRoomName(t *testing.T) {
	f := setup(t, person(1).Fingerprint)
	boss := f.join(t, 1, "boss")
	for _, name := range []string{"a", "Dev", "a b", "방", "aaaaaaaaaaaaaaaaaaaaa", ""} {
		if err := f.CreateRoom(t.Context(), boss, name); !errors.Is(err, chat.ErrRoomName) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if err := f.CreateRoom(t.Context(), boss, "dev-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.CreateRoom(t.Context(), boss, "dev-1"); !errors.Is(err, store.ErrRoomExists) {
		t.Errorf("duplicate: %v", err)
	}
	rooms, err := f.Rooms(t.Context())
	if err != nil || len(rooms) != 2 || rooms[1].Name != "dev-1" {
		t.Errorf("rooms = %+v, %v", rooms, err)
	}
}

func TestRenamingDoesNotDodgeModeration(t *testing.T) {
	f := setup(t, person(1).Fingerprint)
	admin, spammer := f.join(t, 1, "admin"), f.join(t, 2, "spammer")
	if err := f.Send(t.Context(), spammer, 1, "", "junk"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Rename(t.Context(), spammer, "innocent"); err != nil {
		t.Fatal(err)
	}
	if err := f.DeleteLast(t.Context(), admin, 1, "Spammer", 1); err != nil {
		t.Errorf("delete by the old name: %v", err)
	}
	if left := bodies(t, f); len(left) != 0 {
		t.Errorf("left %q", left)
	}
	if err := f.Ban(t.Context(), admin, "spammer"); err != nil {
		t.Errorf("ban by the old name: %v", err)
	}
	if _, err := f.Login(t.Context(), person(2)); !errors.Is(err, chat.ErrBanned) {
		t.Errorf("login after the ban: %v", err)
	}
}
