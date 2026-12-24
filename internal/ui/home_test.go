package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/store"
)

func TestHomeListsRoomsAndDirectChats(t *testing.T) {
	d := atHome(t, &fakeChat{rooms: []store.Room{{ID: 2, Name: "스터디", Unread: 3}, {ID: 3, Name: "jun", Direct: true}}})
	for _, want := range []string{"rooms", "> lobby", "  스터디", " 3", "direct", "  jun", "n  make a room"} {
		if !d.shows(want) {
			t.Errorf("no %q:\n%s", want, d.screen())
		}
	}
	d.press(tea.KeyDown)
	d.press(tea.KeyDown)
	d.press(tea.KeyDown)
	d.press(tea.KeyEnter)
	if !d.shows("@ jun") {
		t.Errorf("opened something else:\n%s", d.screen())
	}
	d.press(tea.KeyEscape)
	if !d.shows("> jun") || !d.shows("make a room") {
		t.Errorf("not back at the list:\n%s", d.screen())
	}
}

func TestNewcomerSeesWhatToDo(t *testing.T) {
	f := &fakeChat{}
	d := atHome(t, f)
	f.with(func() { f.rooms = nil })
	d.feed.events <- hub.Event{Kind: hub.RoomsChanged}
	d.until("empty list", func() bool { return d.shows("You are not in any room yet.") && !d.shows("lobby") })
	d.press(tea.KeyEnter)
	d.press(tea.KeyDown)
	if !d.shows("make a room") {
		t.Errorf("screen:\n%s", d.screen())
	}
}

func TestQuestionsAtHome(t *testing.T) {
	for _, c := range []struct {
		key, typed, want string
		made             store.Room
		title, notice    string
	}{
		{"n", "우리 방", "create 우리 방", store.Room{ID: 5, Name: "우리 방", Owner: "mina"}, "# 우리 방", "Invite code: AAAA-BBBB-CC"},
		{"ㅜ", "dev", "create dev", store.Room{ID: 5, Name: "dev"}, "# dev", "Invite code"},
		{"j", "aaaa-bbbb-cc", "join aaaa-bbbb-cc", store.Room{ID: 5, Name: "dev"}, "# dev", ""},
		{"d", "jun", "dm jun", store.Room{ID: 5, Name: "jun", Direct: true}, "@ jun", ""},
		{"/", "new my room", "create my room", store.Room{ID: 5, Name: "my room"}, "# my room", "Invite code"},
	} {
		f := &fakeChat{created: c.made}
		d := atHome(t, f)
		d.typeText(c.key)
		d.say(c.typed)
		d.until(c.want, func() bool { return f.did(c.want) && d.shows(c.title) && d.shows(c.notice) })
		d.settle()
		if !d.shows(c.notice) || d.model.(*app).input.Value() != "" {
			t.Errorf("%s: notice or input wrong:\n%s", c.key, d.screen())
		}
	}
}

func TestRefusedAnswerCanBeCorrected(t *testing.T) {
	f := &fakeChat{actErr: store.ErrBadCode}
	d := atHome(t, f)
	d.typeText("j")
	d.say("wrong")
	d.until("refusal", func() bool { return d.shows("No room has that code.") })
	if !d.shows("Invite code: wrong") {
		t.Errorf("answer lost:\n%s", d.screen())
	}
	d.press(tea.KeyEscape)
	if d.shows("Invite code") || d.shows("No room") {
		t.Errorf("not cancelled:\n%s", d.screen())
	}
}

func TestRoomCommandsNeedARoom(t *testing.T) {
	d := atHome(t, &fakeChat{})
	d.say("/leave")
	d.until("refusal", func() bool { return d.shows("Open a room first.") })
}

func TestLeavingAndClosing(t *testing.T) {
	for typed, want := range map[string]string{"/leave": "You left the room.", "/close lobby": "The room is gone."} {
		d := inRoom(t, &fakeChat{})
		d.say(typed)
		d.until(want, func() bool { return d.shows(want) && d.shows("make a room") })
		d.settle()
		if d.shows("lobby") {
			t.Errorf("%s: still listed:\n%s", typed, d.screen())
		}
	}
}

func TestRemovedFromTheOpenRoom(t *testing.T) {
	f := &fakeChat{history: numbered(1)}
	d := inRoom(t, f)
	f.with(func() { f.rooms = nil })
	d.feed.events <- hub.Event{Kind: hub.RoomsChanged}
	d.until("sent home", func() bool { return d.shows("You are no longer in that room.") && !d.shows("line-001") })
}

func TestMessageInAnUnknownChatIsNoticed(t *testing.T) {
	f := &fakeChat{}
	d := inRoom(t, f)
	f.with(func() { f.rooms = append(f.rooms, store.Room{ID: 7, Name: "jun", Direct: true, Unread: 1}) })
	d.feed.events <- hub.Event{Kind: hub.MessagePosted, RoomID: 7, UserID: 9}
	d.until("counted", func() bool { return d.shows("  jun         1") })
}

func TestReadingIsSaved(t *testing.T) {
	f := &fakeChat{history: numbered(100)}
	d := inRoom(t, f)
	d.until("saved", func() bool { return f.did("read 1 100") })
	d.settle()
	d.press(tea.KeyPgUp)
	d.post(message(101, "jun", "unseen"))
	d.until("counted", func() bool { return d.shows("1 new") })
	d.press(tea.KeyEscape)
	d.settle()
	if f.did("read 1 101") {
		t.Error("a message below the screen counted as read")
	}
	d.press(tea.KeyEnter)
	d.until("saved on return", func() bool { return f.did("read 1 101") })
	d.settle()
	d.post(message(102, "jun", "last"))
	d.until("shown", func() bool { return d.shows("last") })
	d.do(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	d.until("left", func() bool { return d.exited })
	if !f.did("read 1 102") {
		t.Error("quitting forgot what was read")
	}
}

func TestCountDuringAReloadIsKept(t *testing.T) {
	a := &app{rooms: []store.Room{{ID: 2, Unread: 1}, {ID: 3, Unread: 4}}, touched: map[int64]bool{}}
	a.countUnread(hub.Event{RoomID: 2, UserID: 9})
	a.setRooms([]store.Room{{ID: 2, Unread: 1}, {ID: 3}})
	if a.rooms[0].Unread != 2 || a.rooms[1].Unread != 0 {
		t.Errorf("rooms = %+v", a.rooms)
	}
}

func TestEachRoomKeepsItsOwnText(t *testing.T) {
	d := inRoom(t, &fakeChat{rooms: twoRooms()})
	d.typeText("for lobby")
	d.press(tea.KeyTab)
	if d.shows("for lobby") {
		t.Fatalf("text followed into another room:\n%s", d.screen())
	}
	d.do(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if !d.shows("# lobby") || !d.shows("> for lobby") {
		t.Errorf("text lost:\n%s", d.screen())
	}
}

func TestSentTextDoesNotComeBack(t *testing.T) {
	f := &fakeChat{rooms: twoRooms()}
	d := inRoom(t, f)
	d.typeText("once")
	d.press(tea.KeyEnter)
	d.press(tea.KeyTab)
	d.until("sent", func() bool { return len(f.sentSoFar()) == 1 && !d.model.(*app).busy })
	d.do(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if d.shows("> once") {
		t.Errorf("sent text is back:\n%s", d.screen())
	}
}

func TestHelpClosesOnAnyKey(t *testing.T) {
	d := inRoom(t, &fakeChat{history: numbered(1)})
	d.say("/help")
	if !d.shows("/invite") || d.shows("line-001") {
		t.Fatalf("no help:\n%s", d.screen())
	}
	d.typeText("a")
	if d.shows("/invite") || !d.shows("line-001") || !d.shows("> a") {
		t.Errorf("help stays:\n%s", d.screen())
	}
}

func TestManyRoomsScroll(t *testing.T) {
	var rooms []store.Room
	for i := range 60 {
		rooms = append(rooms, store.Room{ID: int64(i + 2), Name: fmt.Sprintf("room-%02d", i)})
	}
	d := atHome(t, &fakeChat{rooms: rooms})
	for range 60 {
		d.press(tea.KeyDown)
	}
	if !d.shows("> room-59") {
		t.Errorf("picked room not visible:\n%s", d.screen())
	}
	d.press(tea.KeyEnter)
	if !strings.Contains(d.screen(), "> room-59") {
		t.Errorf("open room not visible:\n%s", d.screen())
	}
}

func TestQuickSwitchStillShowsOnline(t *testing.T) {
	f := &fakeChat{}
	d := newDriver(t, f)
	f.with(func() { f.account.UserID, f.account.Nickname = 1, "mina" })
	d.until("list", func() bool { return d.shows("lobby") })
	d.press(tea.KeyEnter)
	d.until("online", func() bool { return f.did("beat " + d.model.(*app).account.Nickname) })
	d.settle()
	if d.model.(*app).lastBeat.IsZero() {
		t.Error("heartbeat not recorded")
	}
}

func TestFailureKeepsTheRoomList(t *testing.T) {
	f := &fakeChat{actErr: errors.New("down"), created: store.Room{ID: 5, Name: "dev"}}
	d := atHome(t, f)
	d.typeText("n")
	d.say("dev")
	d.until("error", func() bool { return d.shows("Something went wrong. Try again.") })
	if !d.shows("lobby") || !d.shows("Room name: dev") {
		t.Errorf("screen:\n%s", d.screen())
	}
}
