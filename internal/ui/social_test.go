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

func TestOnlineList(t *testing.T) {
	f := &fakeChat{online: []string{"jun", "mina"}}
	d := inRoom(t, f)
	d.until("listed", func() bool { return d.shows("online 2") && d.shows("│jun") })
	if !f.did("beat mina 1") {
		t.Error("no heartbeat")
	}
}

func TestGuestIsNotListed(t *testing.T) {
	f := &fakeChat{account: chat.Account{Guest: true}, online: []string{"jun"}}
	d := inRoom(t, f)
	d.until("list shown", func() bool { return d.shows("online 1") })
	if f.did("beat  1") {
		t.Error("guest sent a heartbeat")
	}
}

func TestAdminCommands(t *testing.T) {
	f := &fakeChat{account: chat.Account{Admin: true}}
	d := inRoom(t, f)
	for typed, want := range map[string]string{
		"/room dev": "room dev", "/delete jun": "delete 1 jun 1", "/delete jun 7": "delete 1 jun 7",
		"/ban jun": "ban jun", "/unban jun": "unban jun",
	} {
		d.typeText(typed)
		d.press(tea.KeyEnter)
		d.until(want, func() bool { return f.did(want) && d.shows("Done.") })
	}
	for typed, want := range map[string]string{
		"/ban": "Usage: /ban nick", "/delete jun x": "Usage: /delete nick [count]", "/nick a b": "Usage: /nick name",
	} {
		d.model.(*app).input.Reset()
		d.typeText(typed)
		d.press(tea.KeyEnter)
		d.until(want, func() bool { return d.shows(want) })
	}
	d.model.(*app).input.Reset()
	d.typeText("/help")
	d.press(tea.KeyEnter)
	d.until("admin help", func() bool { return d.shows("/ban nick") })
}

func TestModerationErrorsAreExplained(t *testing.T) {
	for err, want := range map[error]string{
		chat.ErrNotAdmin:    "Only admins can do that.",
		chat.ErrAdminBan:    "Admins cannot be banned.",
		chat.ErrRoomName:    "Use 2 to 20 of a-z, 0-9 and -.",
		store.ErrRoomExists: "That room already exists.",
		store.ErrNotFound:   "No such nickname.",
		errors.New("other"): "Something went wrong. Try again.",
	} {
		if got := explain(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
}
