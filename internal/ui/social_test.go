package ui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/store"
)

func twoRooms() []store.Room { return []store.Room{{ID: 2, Name: "dev"}} }

func TestUnreadCount(t *testing.T) {
	d := inRoom(t, &fakeChat{rooms: twoRooms()})
	for range 2 {
		d.feed.events <- hub.Event{Kind: hub.MessagePosted, RoomID: 2, UserID: 9}
	}
	d.feed.events <- hub.Event{Kind: hub.MessagePosted, RoomID: 2, UserID: 1}
	d.until("count", func() bool { return d.shows("  dev         2") })
	d.settle()
	if !d.shows("  dev         2") {
		t.Errorf("own message counted:\n%s", d.screen())
	}
	d.press(tea.KeyTab)
	d.until("switched", func() bool { return d.shows("# dev") })
	if d.shows("dev         2") {
		t.Error("count not cleared")
	}
}

func TestNewRoomAppears(t *testing.T) {
	f := &fakeChat{}
	d := inRoom(t, f)
	f.with(func() { f.rooms = append(f.rooms, store.Room{ID: 2, Name: "dev"}) })
	d.feed.events <- hub.Event{Kind: hub.RoomsChanged}
	d.until("room listed", func() bool { return d.shows("  dev") })
}

func TestDeletedMessagesDisappear(t *testing.T) {
	f := &fakeChat{history: numbered(3)}
	d := inRoom(t, f)
	f.with(func() { f.history = f.history[:2] })
	d.feed.events <- hub.Event{Kind: hub.MessagesGone, RoomID: 1}
	d.until("removed", func() bool { return !d.shows("line-003") && d.shows("line-002") })
}

func TestBanEventEndsOnlyThatUser(t *testing.T) {
	d := inRoom(t, &fakeChat{})
	d.feed.events <- hub.Event{Kind: hub.UserBanned, UserID: 9}
	d.settle()
	if !d.shows("# lobby") {
		t.Fatal("wrong user removed")
	}
	d.feed.events <- hub.Event{Kind: hub.UserBanned, UserID: 1}
	d.until("removed", func() bool { return d.shows("This key is banned.") })
}

func TestMissedBanIsFoundOnReload(t *testing.T) {
	f := &fakeChat{}
	d := inRoom(t, f)
	f.with(func() { f.loginErr = chat.ErrBanned })
	d.feed.behind = true
	d.feed.events <- hub.Event{Kind: hub.Missed}
	d.until("removed", func() bool { return d.shows("This key is banned.") })
}

func TestPeopleList(t *testing.T) {
	d := inRoom(t, &fakeChat{people: []store.Person{{Nickname: "jun", Online: true}, {Nickname: "sol"}}})
	d.until("listed", func() bool { return d.shows("online 1/2") && d.shows("│jun") && d.shows("│sol") })
}

func TestCommands(t *testing.T) {
	f := &fakeChat{account: chat.Account{Admin: true}}
	d := inRoom(t, f)
	for _, c := range []struct{ typed, want, notice string }{
		{"/delete jun", "delete 1 jun 1", "Done."}, {"/delete jun 7", "delete 1 jun 7", "Done."},
		{"/ban jun", "ban jun", "Done."}, {"/unban jun", "unban jun", "Done."},
		{"/invite", "invite 1", "Invite code: AAAA-BBBB-CC"}, {"/invite new", "renew 1", "Invite code: NEWW-BBBB-CC"},
		{"/kick jun", "kick 1 jun", "New invite code: NEWW-BBBB-CC"},
	} {
		d.say(c.typed)
		d.until(c.want, func() bool { return f.did(c.want) && d.shows(c.notice) })
	}
	for typed, want := range map[string]string{
		"/ban": "Usage: /ban nick", "/delete jun x": "Usage: /delete nick [n]", "/nick a b": "Usage: /nick name",
		"/new": "Usage: /new name", "/join": "Usage: /join code", "/dm": "Usage: /dm nick", "/kick": "Usage: /kick nick",
		"/close": "Usage: /close lobby", "/close dev": "Usage: /close lobby", "/leave now": "Usage: /leave",
	} {
		d.model.(*app).input.Reset()
		d.say(typed)
		d.until(want, func() bool { return d.shows(want) })
	}
	if f.did("close 1") || f.did("leave 1") {
		t.Error("left or closed by a mistyped command")
	}
	d.model.(*app).input.Reset()
	d.say("/help")
	d.until("admin help", func() bool { return d.shows("/ban nick") })
}

func TestModerationErrorsAreExplained(t *testing.T) {
	for err, want := range map[error]string{
		chat.ErrNotAdmin:        "Only admins can do that.",
		chat.ErrAdminBan:        "Admins cannot be banned.",
		chat.ErrRoomName:        "Use 1 to 20 characters.",
		chat.ErrMakingFast:      "Too many new rooms. Try again in an hour.",
		chat.ErrTooManyTries:    "Too many wrong codes. Try again in 10 minutes.",
		store.ErrBadCode:        "No room has that code.",
		store.ErrRoomFull:       "That room is full.",
		store.ErrTooManyRooms:   "You have too many rooms. Leave one first.",
		store.ErrTooManyDirects: "You have too many direct chats. Leave one first.",
		store.ErrNotOwner:       "Only the room owner can do that.",
		store.ErrNotMember:      "You are no longer in that room.",
		store.ErrAlone:          "They left this chat. Use /dm to invite them again.",
		store.ErrNotFound:       "Nobody you share a room with has that nickname.",
		errors.New("other"):     "Something went wrong. Try again.",
	} {
		if got := explain(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
}
