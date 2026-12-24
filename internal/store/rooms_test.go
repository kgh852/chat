package store_test

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/store/storetest"
)

type town struct {
	*store.Store
	db storetest.Database
	t  *testing.T
}

func newTown(t *testing.T) town {
	db := storetest.New(t)
	return town{db.Open(t), db, t}
}

func (w town) user(name string) int64 {
	w.t.Helper()
	u, err := w.CreateUser(w.t.Context(), name, name)
	must(w.t, err)
	return u.ID
}

func (w town) room(owner int64, code string) int64 {
	w.t.Helper()
	id, err := w.CreateRoom(w.t.Context(), owner, "room "+code, code)
	must(w.t, err)
	return id
}

func (w town) join(user int64, code string) {
	w.t.Helper()
	_, err := w.JoinRoom(w.t.Context(), user, code)
	must(w.t, err)
}

func (w town) say(room, user int64, body string) store.Message {
	w.t.Helper()
	m, err := w.InsertMessage(w.t.Context(), room, user, "", body)
	must(w.t, err)
	return m
}

func (w town) rooms(user int64) []store.Room {
	w.t.Helper()
	rooms, err := w.Rooms(w.t.Context(), user)
	must(w.t, err)
	return rooms
}

func TestOnlyMembersReadAndWrite(t *testing.T) {
	w := newTown(t)
	mina, stranger := w.user("mina"), w.user("stranger")
	room := w.room(mina, "A")
	w.say(room, mina, "secret")
	if rooms := w.rooms(stranger); len(rooms) != 0 {
		t.Errorf("a stranger sees %+v", rooms)
	}
	if page, err := w.MessagesBefore(t.Context(), stranger, room, 0, 10); err != nil || len(page) != 0 {
		t.Errorf("a stranger reads %+v, %v", page, err)
	}
	if people, err := w.People(t.Context(), stranger, room); err != nil || len(people) != 0 {
		t.Errorf("a stranger lists %+v, %v", people, err)
	}
	if _, err := w.InsertMessage(t.Context(), room, stranger, "", "hi"); !errors.Is(err, store.ErrNotMember) {
		t.Errorf("a stranger writes: %v", err)
	}
	if page, err := w.MessagesBefore(t.Context(), mina, room, 0, 10); err != nil || len(page) != 1 {
		t.Errorf("a member reads %+v, %v", page, err)
	}
}

func TestJoinWithCode(t *testing.T) {
	w := newTown(t)
	mina, jun := w.user("mina"), w.user("jun")
	room := w.room(mina, "A")
	w.say(room, mina, "before")
	if _, err := w.JoinRoom(t.Context(), jun, "B"); !errors.Is(err, store.ErrBadCode) {
		t.Errorf("wrong code: %v", err)
	}
	w.join(jun, "A")
	w.join(jun, "A")
	got := w.rooms(jun)
	want := store.Room{ID: room, Name: "room A", OwnerID: mina, Owner: "mina"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("rooms = %+v", got)
	}
}

func TestUnreadSurvivesLeavingTheApp(t *testing.T) {
	w := newTown(t)
	mina, jun := w.user("mina"), w.user("jun")
	room := w.room(mina, "A")
	w.join(jun, "A")
	first := w.say(room, mina, "one")
	w.say(room, mina, "two")
	w.say(room, jun, "own")
	if got := w.rooms(jun)[0].Unread; got != 2 {
		t.Errorf("unread = %d, want 2", got)
	}
	must(t, w.MarkRead(t.Context(), jun, room, first.ID))
	must(t, w.MarkRead(t.Context(), jun, room, first.ID-1))
	if got := w.rooms(jun)[0].Unread; got != 1 {
		t.Errorf("unread = %d, want 1", got)
	}
	for range 150 {
		w.say(room, mina, "more")
	}
	if got := w.rooms(jun)[0].Unread; got != 100 {
		t.Errorf("unread = %d, want the cap", got)
	}
}

func TestLimitsHoldUnderARace(t *testing.T) {
	w := newTown(t)
	mina := w.user("mina")
	room := w.room(mina, "A")
	w.db.Exec(t, "INSERT INTO users (fingerprint, nickname) SELECT 'f' || n, 'f' || n FROM generate_series(1, 48) n")
	w.db.Exec(t, "INSERT INTO members (room_id, user_id) SELECT $1, id FROM users WHERE fingerprint LIKE 'f%'", room)
	var wg sync.WaitGroup
	var joined atomic.Int64
	for i := range 5 {
		late := w.user(fmt.Sprintf("late%d", i))
		wg.Go(func() {
			_, err := w.JoinRoom(t.Context(), late, "A")
			if err == nil {
				joined.Add(1)
			} else if !errors.Is(err, store.ErrRoomFull) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if joined.Load() != 1 {
		t.Errorf("%d took the last place", joined.Load())
	}
	var made atomic.Int64
	for i := range 10 {
		wg.Go(func() {
			_, err := w.CreateRoom(t.Context(), mina, "x", fmt.Sprint("R", i))
			if err == nil {
				made.Add(1)
			} else if !errors.Is(err, store.ErrTooManyRooms) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if made.Load() != 4 {
		t.Errorf("%d more rooms made, want 4", made.Load())
	}
}

func TestJoinedRoomLimit(t *testing.T) {
	w := newTown(t)
	mina, jun := w.user("mina"), w.user("jun")
	w.db.Exec(t, "INSERT INTO rooms (name, created_by, invite_code) SELECT 'r', $1, 'C' || n FROM generate_series(1, 21) n", mina)
	for i := range 20 {
		w.join(jun, fmt.Sprint("C", i+1))
	}
	if _, err := w.JoinRoom(t.Context(), jun, "C21"); !errors.Is(err, store.ErrTooManyRooms) {
		t.Errorf("21st room: %v", err)
	}
}

func TestDirectChat(t *testing.T) {
	w := newTown(t)
	mina, jun, stranger := w.user("mina"), w.user("jun"), w.user("stranger")
	w.room(mina, "A")
	if _, err := w.OpenDirect(t.Context(), mina, jun); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("without a shared room: %v", err)
	}
	w.join(jun, "A")
	chat, err := w.OpenDirect(t.Context(), jun, mina)
	must(t, err)
	if again, err := w.OpenDirect(t.Context(), mina, jun); err != nil || again != chat {
		t.Errorf("opened %d then %d, %v", chat, again, err)
	}
	w.say(chat, jun, "psst")
	got := w.rooms(mina)
	want := store.Room{ID: chat, Name: "jun", Direct: true, Unread: 1}
	if len(got) != 2 || got[1] != want {
		t.Errorf("rooms = %+v", got)
	}
	if _, err := w.InsertMessage(t.Context(), chat, stranger, "", "hi"); !errors.Is(err, store.ErrNotMember) {
		t.Errorf("a stranger writes: %v", err)
	}
	must(t, w.LeaveRoom(t.Context(), mina, chat))
	if _, err := w.InsertMessage(t.Context(), chat, jun, "", "hello?"); !errors.Is(err, store.ErrAlone) {
		t.Errorf("writing to someone who left: %v", err)
	}
	if again, err := w.OpenDirect(t.Context(), jun, mina); err != nil || again != chat {
		t.Errorf("reopened %d, %v", again, err)
	}
	w.say(chat, jun, "back")
}

func TestOwnerLeaves(t *testing.T) {
	w := newTown(t)
	mina, jun := w.user("mina"), w.user("jun")
	room := w.room(mina, "A")
	w.join(jun, "A")
	must(t, w.LeaveRoom(t.Context(), mina, room))
	if got := w.rooms(jun); len(got) != 1 || got[0].OwnerID != jun {
		t.Errorf("rooms = %+v", got)
	}
	must(t, w.LeaveRoom(t.Context(), jun, room))
	if _, err := w.JoinRoom(t.Context(), mina, "A"); !errors.Is(err, store.ErrBadCode) {
		t.Errorf("joining an abandoned room: %v", err)
	}
}

func TestKickChangesTheCode(t *testing.T) {
	w := newTown(t)
	mina, jun, sol := w.user("mina"), w.user("jun"), w.user("sol")
	room := w.room(mina, "A")
	w.join(jun, "A")
	if err := w.Kick(t.Context(), jun, room, mina, "B"); !errors.Is(err, store.ErrNotOwner) {
		t.Errorf("a member kicks the owner: %v", err)
	}
	if err := w.Kick(t.Context(), mina, room, sol, "B"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("kicking someone outside: %v", err)
	}
	must(t, w.Kick(t.Context(), mina, room, jun, "B"))
	if rooms := w.rooms(jun); len(rooms) != 0 {
		t.Errorf("still in %+v", rooms)
	}
	if _, err := w.JoinRoom(t.Context(), jun, "A"); !errors.Is(err, store.ErrBadCode) {
		t.Errorf("old code: %v", err)
	}
	if code, err := w.InviteCode(t.Context(), mina, room); err != nil || code != "B" {
		t.Errorf("code = %q, %v", code, err)
	}
	if _, err := w.InviteCode(t.Context(), jun, room); !errors.Is(err, store.ErrNotOwner) {
		t.Errorf("code for someone else: %v", err)
	}
}

func TestClosedRoomIsSweptAway(t *testing.T) {
	w := newTown(t)
	mina, jun := w.user("mina"), w.user("jun")
	room := w.room(mina, "A")
	w.join(jun, "A")
	w.say(room, mina, "hi")
	if err := w.CloseRoom(t.Context(), jun, room); !errors.Is(err, store.ErrNotOwner) {
		t.Errorf("a member closes the room: %v", err)
	}
	must(t, w.CloseRoom(t.Context(), mina, room))
	if len(w.rooms(jun)) != 0 || len(w.rooms(mina)) != 0 {
		t.Error("closed room still listed")
	}
	must(t, w.Sweep(t.Context(), 30*24*time.Hour))
	if n := w.db.Count(t, "SELECT count(*) FROM rooms"); n != 0 {
		t.Errorf("%d rooms left", n)
	}
	if n := w.db.Count(t, "SELECT count(*) FROM messages"); n != 0 {
		t.Errorf("%d messages left", n)
	}
}

func TestPeople(t *testing.T) {
	w := newTown(t)
	mina, jun := w.user("mina"), w.user("jun")
	room := w.room(mina, "A")
	w.join(jun, "A")
	must(t, w.Beat(t.Context(), "first", mina))
	people, err := w.People(t.Context(), jun, room)
	must(t, err)
	want := []store.Person{{Nickname: "mina", Online: true}, {Nickname: "jun"}}
	if !slices.Equal(people, want) {
		t.Errorf("people = %+v", people)
	}
}

func TestUpgradeKeepsConversations(t *testing.T) {
	db := storetest.New(t)
	st := db.OpenAt(t, 5)
	db.Exec(t, "INSERT INTO users (fingerprint, nickname) VALUES ('a', 'mina'), ('b', 'jun'), ('c', 'quiet')")
	db.Exec(t, "INSERT INTO rooms (name, created_by) VALUES ('dev', 2), ('empty', 1)")
	db.Exec(t, "INSERT INTO messages (room_id, user_id, body) VALUES (1, 1, 'hello'), (1, 2, 'hi'), (2, 1, 'code'), (2, 2, 'yes')")
	must(t, st.Migrate(t.Context()))
	for user, want := range map[int64][]store.Room{
		1: {{ID: 1, Name: "lobby", OwnerID: 1, Owner: "mina"}, {ID: 2, Name: "dev", OwnerID: 2, Owner: "jun"}},
		2: {{ID: 1, Name: "lobby", OwnerID: 1, Owner: "mina"}, {ID: 2, Name: "dev", OwnerID: 2, Owner: "jun"}},
		3: {},
	} {
		got, err := st.Rooms(t.Context(), user)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("user %d sees %+v, %v", user, got, err)
		}
	}
	if code, err := st.InviteCode(t.Context(), 1, 1); err != nil || code != "" {
		t.Errorf("code of an upgraded room = %q, %v", code, err)
	}
	must(t, st.RenewCode(t.Context(), 1, 1, "NEW"))
	_, err := st.JoinRoom(t.Context(), 3, "NEW")
	must(t, err)
}
