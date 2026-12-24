package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
)

func numbered(n int) []store.Message {
	var all []store.Message
	for i := range n {
		all = append(all, message(int64(i+1), "jun", fmt.Sprintf("line-%03d", i+1)))
	}
	return all
}

func TestMessagesShowTimeInKoreaAndAuthor(t *testing.T) {
	d := inRoom(t, &fakeChat{history: []store.Message{message(1, "jun", "안녕하세요")}})
	if !d.shows("14:02 jun 안녕하세요") {
		t.Errorf("screen:\n%s", d.screen())
	}
}

func TestSendingClearsTheInput(t *testing.T) {
	f := &fakeChat{}
	d := inRoom(t, f)
	d.typeText("안녕")
	d.press(tea.KeyEnter)
	d.until("sent", func() bool { return !d.shows("> 안녕") })
	if !slices.Equal(f.sentSoFar(), []string{"안녕"}) {
		t.Errorf("sent %q", f.sentSoFar())
	}
}

func TestPasteWithNewlinesIsOneMessage(t *testing.T) {
	f := &fakeChat{}
	d := inRoom(t, f)
	d.do(tea.PasteMsg{Content: "a\nb\nc"})
	d.press(tea.KeyEnter)
	d.until("sent", func() bool { return len(f.sentSoFar()) > 0 })
	d.settle()
	if !slices.Equal(f.sentSoFar(), []string{"a b c"}) {
		t.Errorf("sent %q", f.sentSoFar())
	}
}

func TestFailedSendKeepsText(t *testing.T) {
	f := &fakeChat{sendErr: errors.New("down")}
	d := inRoom(t, f)
	d.typeText("important")
	d.press(tea.KeyEnter)
	d.until("error", func() bool { return d.shows("Something went wrong. Try again.") })
	if !d.shows("> important") {
		t.Errorf("text lost:\n%s", d.screen())
	}
	f.with(func() { f.sendErr = nil })
	d.press(tea.KeyEnter)
	d.until("sent", func() bool { return len(f.sentSoFar()) == 1 && !d.shows("> important") })
}

func TestBanWhileTalkingEndsTheSession(t *testing.T) {
	d := inRoom(t, &fakeChat{sendErr: chat.ErrBanned})
	d.typeText("hi")
	d.press(tea.KeyEnter)
	d.until("reason", func() bool { return d.shows("This key is banned.") })
}

func TestNewMessageAppears(t *testing.T) {
	d := inRoom(t, &fakeChat{history: numbered(50)})
	d.post(message(51, "jun", "fresh"))
	d.until("new message", func() bool { return d.shows("fresh") })
}

func TestScrollIsKept(t *testing.T) {
	d := inRoom(t, &fakeChat{history: numbered(100)})
	d.press(tea.KeyPgUp)
	before := bodyOf(d.screen())
	d.post(message(101, "jun", "fresh"))
	d.until("counter", func() bool { return d.shows("1 new") })
	if after := bodyOf(d.screen()); after != before {
		t.Errorf("view moved:\n%s\nwas\n%s", after, before)
	}
	d.press(tea.KeyPgDown)
	d.press(tea.KeyPgDown)
	if !d.shows("fresh") || d.shows("1 new") {
		t.Errorf("did not catch up:\n%s", d.screen())
	}
}

func bodyOf(screen string) string {
	lines := strings.Split(screen, "\n")
	return strings.Join(lines[2:len(lines)-3], "\n")
}

func TestScrollLoadsOlder(t *testing.T) {
	d := inRoom(t, &fakeChat{history: numbered(250)})
	for range 40 {
		d.press(tea.KeyPgUp)
		d.settle()
		if d.shows("line-001") {
			return
		}
	}
	t.Errorf("never reached the first message:\n%s", d.screen())
}

func TestHeldMessagesAreCapped(t *testing.T) {
	d := inRoom(t, &fakeChat{history: numbered(1)})
	for i := range 600 {
		d.post(message(int64(i+2), "jun", "x"))
	}
	d.settle()
	if n := len(d.model.(*app).log.entries); n != 500 {
		t.Errorf("holding %d", n)
	}
}

func TestBehindReloads(t *testing.T) {
	f := &fakeChat{history: numbered(1)}
	d := inRoom(t, f)
	f.with(func() { f.history = numbered(5) })
	d.feed.behind = true
	d.feed.events <- hub.Event{Kind: hub.Missed}
	d.until("reloaded", func() bool { return d.shows("line-005") })
	for i := 1; i <= 5; i++ {
		if strings.Count(d.screen(), fmt.Sprintf("line-%03d", i)) != 1 {
			t.Errorf("line %d not shown once:\n%s", i, d.screen())
		}
	}
}

func TestOutOfOrderMessagesAreSorted(t *testing.T) {
	d := inRoom(t, &fakeChat{history: numbered(1)})
	d.post(message(3, "jun", "third"))
	d.post(message(2, "jun", "second"))
	d.post(message(2, "jun", "second"))
	d.until("both", func() bool { return d.shows("second") && d.shows("third") })
	d.settle()
	if s := d.screen(); strings.Index(s, "second") > strings.Index(s, "third") || strings.Count(s, "second") != 1 {
		t.Errorf("screen:\n%s", s)
	}
}

func TestLongMessageCannotFakeAnotherLine(t *testing.T) {
	body := strings.Repeat(" ", 60) + "14:02 boss you are fired" + strings.Repeat(" 14:02 boss hi", 10)
	d := inRoom(t, &fakeChat{history: []store.Message{message(1, "jun", "x"), message(2, "jun", body), message(3, "jun", "end")}})
	for line := range strings.SplitSeq(d.screen(), "\n") {
		_, middle, ok := strings.Cut(line, "│")
		if ok && strings.HasPrefix(middle, "14:02 boss") {
			t.Errorf("forged line %q", line)
		}
	}
}

func TestSizes(t *testing.T) {
	mixed := []store.Message{message(1, "구현", "안녕하세요 여러분 👨‍👩‍👧 hello"), message(2, "jun", strings.Repeat("한글", 100)), message(3, "jun", "end")}
	naming := newDriver(t, &fakeChat{loginErr: chat.ErrNotRegistered})
	naming.until("form", func() bool { return naming.shows("Pick a nickname") })
	room := inRoom(t, &fakeChat{history: mixed})
	room.typeText("긴 입력입니다 그리고 더 길게 씁니다")
	home := atHome(t, &fakeChat{rooms: []store.Room{{ID: 2, Name: strings.Repeat("방", 20), Unread: 120}, {ID: 3, Name: "jun", Direct: true}}})
	asking := atHome(t, &fakeChat{})
	asking.typeText("j긴 코드")
	helping := inRoom(t, &fakeChat{})
	helping.say("/help")
	keyless := newDriver(t, &fakeChat{account: chat.Account{Guest: true}})
	keyless.until("keyless", func() bool { return keyless.shows("ssh-keygen") })
	for _, d := range []*driver{naming, room, home, asking, helping, keyless} {
		for width := 1; width <= 120; width++ {
			for height := 1; height <= 40; height++ {
				d.do(tea.WindowSizeMsg{Width: width, Height: height})
				view := d.model.View()
				lines := strings.Split(view.Content, "\n")
				if len(lines) > height {
					t.Fatalf("%dx%d: %d lines", width, height, len(lines))
				}
				for _, line := range lines {
					if w := ansi.StringWidth(line); w > width {
						t.Fatalf("%dx%d: line of %d: %q", width, height, w, ansi.Strip(line))
					}
				}
				if c := view.Cursor; c != nil && (c.X >= width || c.Y >= height || c.X < 0 || c.Y < 0) {
					t.Fatalf("%dx%d: cursor at %d,%d", width, height, c.X, c.Y)
				}
			}
		}
	}
}

func TestColumnsCollapse(t *testing.T) {
	d := inRoom(t, &fakeChat{})
	for _, c := range []struct {
		width         int
		rooms, online bool
	}{{80, true, true}, {72, true, true}, {71, true, false}, {50, true, false}, {49, false, false}} {
		d.do(tea.WindowSizeMsg{Width: c.width, Height: 24})
		if d.shows("rooms ") != c.rooms || d.shows("online") != c.online {
			t.Errorf("width %d:\n%s", c.width, d.screen())
		}
	}
}

func TestCursorSitsAfterKoreanText(t *testing.T) {
	d := inRoom(t, &fakeChat{})
	d.typeText("안녕")
	c := d.model.View().Cursor
	if c == nil || c.X != 6 || c.Y != 22 {
		t.Errorf("cursor = %+v", c)
	}
}

func TestLeavingClosesTheFeed(t *testing.T) {
	closed := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	f := &fakeChat{account: chat.Account{UserID: 1, Nickname: "mina"}, rooms: []store.Room{{ID: 1, Name: "lobby"}}, left: make(chan struct{})}
	subscribe := func(_, roomID int64) Feed {
		if roomID == 0 {
			return closingFeed{make(chan struct{})}
		}
		return closingFeed{closed}
	}
	d := &driver{t: t, chat: f, queue: make(chan tea.Msg, 10)}
	d.model = New(ctx, f, subscribe, sshd.Identity{Fingerprint: "x"})
	d.run(d.model.Init())
	d.do(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.until("list", func() bool { return d.shows("lobby") })
	d.press(tea.KeyEnter)
	cancel()
	<-closed
	<-f.left
}

type closingFeed struct{ closed chan struct{} }

func (f closingFeed) Events() <-chan hub.Event { return nil }
func (f closingFeed) Behind() bool             { return false }
func (f closingFeed) Close()                   { close(f.closed) }

func TestResendingAfterAnErrorKeepsTheKey(t *testing.T) {
	f := &fakeChat{sendErr: errors.New("timed out")}
	d := inRoom(t, f)
	tries := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.keys)
	}
	enter := func() {
		before := tries()
		d.press(tea.KeyEnter)
		d.until("send finished", func() bool { return tries() == before+1 && !d.model.(*app).busy })
	}
	d.typeText("hello")
	enter()
	f.with(func() { f.sendErr = nil })
	enter()
	d.typeText("hello")
	enter()
	f.with(func() { f.sendErr = errors.New("timed out") })
	d.typeText("one")
	enter()
	d.typeText(" more")
	enter()
	keys := f.keys
	if keys[0] == "" || keys[0] != keys[1] {
		t.Errorf("resend used %q then %q", keys[0], keys[1])
	}
	if keys[2] == keys[1] {
		t.Error("the same text sent on purpose reused the key")
	}
	if keys[4] == keys[3] {
		t.Error("edited text reused the key")
	}
}

func TestReloadKeepsThePlaceInOldMessages(t *testing.T) {
	f := &fakeChat{history: numbered(250)}
	d := inRoom(t, f)
	for !d.shows("line-040") {
		d.press(tea.KeyPgUp)
		d.settle()
	}
	before := bodyOf(d.screen())
	loads := d.model.(*app).loads
	f.with(func() { f.history = append(f.history[:240:240], f.history[245:]...) })
	d.feed.events <- hub.Event{Kind: hub.MessagesGone, RoomID: 1}
	d.until("reloaded", func() bool { return d.model.(*app).loads > loads })
	d.settle()
	if after := bodyOf(d.screen()); after != before {
		t.Errorf("view moved:\n%s\nwas\n%s", after, before)
	}
}
