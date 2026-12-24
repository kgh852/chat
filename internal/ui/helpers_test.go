package ui

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
)

type fakeChat struct {
	mu       sync.Mutex
	loginErr error
	account  chat.Account
	register func(nickname string) error
	sendErr  error
	sent     []string
	keys     []string
	rooms    []store.Room
	history  []store.Message
	people   []store.Person
	created  store.Room
	actErr   error
	done     []string
	left     chan struct{}
}

func (f *fakeChat) act(what string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.done = append(f.done, what)
	return f.actErr
}

func (f *fakeChat) add(what string) (int64, error) {
	if err := f.act(what); err != nil {
		return 0, err
	}
	f.with(func() { f.rooms = append(f.rooms, f.created) })
	return f.created.ID, nil
}

func (f *fakeChat) CreateRoom(_ context.Context, _ chat.Account, name string) (int64, string, error) {
	id, err := f.add("create " + name)
	return id, "AAAA-BBBB-CC", err
}

func (f *fakeChat) JoinRoom(_ context.Context, _ chat.Account, code string) (int64, error) {
	return f.add("join " + code)
}

func (f *fakeChat) OpenDirect(_ context.Context, _ chat.Account, nickname string) (int64, error) {
	return f.add("dm " + nickname)
}

func (f *fakeChat) InviteCode(_ context.Context, _ chat.Account, roomID int64) (string, error) {
	return "AAAA-BBBB-CC", f.act(fmt.Sprintf("invite %d", roomID))
}

func (f *fakeChat) RenewCode(_ context.Context, _ chat.Account, roomID int64) (string, error) {
	return "NEWW-BBBB-CC", f.act(fmt.Sprintf("renew %d", roomID))
}

func (f *fakeChat) Kick(_ context.Context, _ chat.Account, roomID int64, nickname string) (string, error) {
	return "NEWW-BBBB-CC", f.act(fmt.Sprintf("kick %d %s", roomID, nickname))
}

func (f *fakeChat) LeaveRoom(_ context.Context, _ chat.Account, roomID int64) error {
	return f.drop(fmt.Sprintf("leave %d", roomID), roomID)
}

func (f *fakeChat) CloseRoom(_ context.Context, _ chat.Account, roomID int64) error {
	return f.drop(fmt.Sprintf("close %d", roomID), roomID)
}

func (f *fakeChat) drop(what string, roomID int64) error {
	if err := f.act(what); err != nil {
		return err
	}
	f.with(func() { f.rooms = slices.DeleteFunc(f.rooms, func(r store.Room) bool { return r.ID == roomID }) })
	return nil
}

func (f *fakeChat) MarkRead(_ context.Context, _ chat.Account, roomID, messageID int64) error {
	return f.act(fmt.Sprintf("read %d %d", roomID, messageID))
}

func (f *fakeChat) DeleteLast(_ context.Context, _ chat.Account, roomID int64, nickname string, count int) error {
	return f.act(fmt.Sprintf("delete %d %s %d", roomID, nickname, count))
}

func (f *fakeChat) Ban(_ context.Context, _ chat.Account, nickname string) error {
	return f.act("ban " + nickname)
}

func (f *fakeChat) Unban(_ context.Context, _ chat.Account, nickname string) error {
	return f.act("unban " + nickname)
}

func (f *fakeChat) Beat(_ context.Context, a chat.Account, _ string) error {
	return f.act("beat " + a.Nickname)
}

func (f *fakeChat) People(context.Context, chat.Account, int64) ([]store.Person, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.people, nil
}

func (f *fakeChat) Leave(context.Context, string) error {
	if f.left != nil {
		close(f.left)
	}
	return nil
}

func (f *fakeChat) did(what string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Contains(f.done, what)
}

func (f *fakeChat) with(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fakeChat) Login(context.Context, sshd.Identity) (chat.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.account, f.loginErr
}

func (f *fakeChat) Register(_ context.Context, _ sshd.Identity, nickname string) (chat.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.register(nickname); err != nil {
		return chat.Account{}, err
	}
	return chat.Account{UserID: 1, Nickname: nickname}, nil
}

func (f *fakeChat) Rename(_ context.Context, a chat.Account, nickname string) (chat.Account, error) {
	a.Nickname = nickname
	return a, nil
}

func (f *fakeChat) Send(_ context.Context, _ chat.Account, _ int64, key, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keys = append(f.keys, key)
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sent = append(f.sent, body)
	return nil
}

func (f *fakeChat) History(_ context.Context, _ chat.Account, _, beforeID int64) ([]store.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var page []store.Message
	for _, m := range f.history {
		if beforeID == 0 || m.ID < beforeID {
			page = append(page, m)
		}
	}
	return page[max(len(page)-100, 0):], nil
}

func (f *fakeChat) Rooms(context.Context, chat.Account) ([]store.Room, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rooms), nil
}

type fakeFeed struct {
	events chan hub.Event
	behind bool
}

func (f *fakeFeed) Events() <-chan hub.Event { return f.events }

func (f *fakeFeed) Behind() bool {
	was := f.behind
	f.behind = false
	return was
}

func (f *fakeFeed) Close() {}

type roomFeed struct{ *fakeFeed }

type driver struct {
	t      *testing.T
	chat   *fakeChat
	feed   *fakeFeed
	model  tea.Model
	queue  chan tea.Msg
	exited bool
}

func message(id int64, nickname, body string) store.Message {
	at := time.Date(2026, 12, 24, 5, 2, 0, 0, time.UTC)
	return store.Message{ID: id, RoomID: 1, UserID: id%3 + 1, Nickname: nickname, Body: body, At: at}
}

func newDriver(t *testing.T, f *fakeChat) *driver {
	t.Helper()
	f.rooms = append([]store.Room{{ID: 1, Name: "lobby", OwnerID: 9, Owner: "boss"}}, f.rooms...)
	feed := &fakeFeed{events: make(chan hub.Event, 1000)}
	subscribe := func(int64, int64) Feed { return &roomFeed{feed} }
	d := &driver{t: t, chat: f, feed: feed, queue: make(chan tea.Msg, 1000)}
	d.model = New(t.Context(), f, subscribe, sshd.Identity{Fingerprint: "SHA256:x", LoginName: "mina"})
	d.run(d.model.Init())
	d.do(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d
}

func inRoom(t *testing.T, f *fakeChat) *driver {
	t.Helper()
	d := atHome(t, f)
	d.press(tea.KeyEnter)
	d.until("room opened", func() bool { return d.shows("# lobby") })
	if n := len(f.history); n > 0 {
		d.until("history shown", func() bool { return d.shows(f.history[n-1].Body) })
	}
	return d
}

func atHome(t *testing.T, f *fakeChat) *driver {
	t.Helper()
	f.account = chat.Account{UserID: 1, Nickname: "mina", Admin: f.account.Admin}
	d := newDriver(t, f)
	d.until("room list", func() bool { return d.shows("make a room") })
	d.settle()
	return d
}

func (d *driver) say(line string) {
	d.t.Helper()
	d.typeText(line)
	d.press(tea.KeyEnter)
}

func (d *driver) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	go func() {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, c := range batch {
				d.run(c)
			}
			return
		}
		if msg != nil && reflect.TypeOf(msg).PkgPath() != "" {
			d.queue <- msg
		}
	}()
}

func (d *driver) do(msg tea.Msg) {
	d.t.Helper()
	if _, ok := msg.(tea.QuitMsg); ok {
		d.exited = true
		return
	}
	var cmd tea.Cmd
	d.model, cmd = d.model.Update(msg)
	_ = d.model.View()
	d.run(cmd)
}

func (d *driver) until(what string, ok func() bool) {
	d.t.Helper()
	deadline := time.After(3 * time.Second)
	for !ok() {
		select {
		case msg := <-d.queue:
			d.do(msg)
		case <-deadline:
			d.t.Fatalf("timed out: %s\n%s", what, d.screen())
		}
	}
}

func (d *driver) settle() {
	d.t.Helper()
	for {
		select {
		case msg := <-d.queue:
			d.do(msg)
		case <-time.After(50 * time.Millisecond):
			return
		}
	}
}

func (d *driver) screen() string {
	return ansi.Strip(d.model.View().Content)
}

func (d *driver) shows(s string) bool {
	return strings.Contains(d.screen(), s)
}

func (d *driver) typeText(s string) {
	d.t.Helper()
	for _, r := range s {
		d.do(tea.KeyPressMsg{Text: string(r), Code: r})
	}
}

func (d *driver) press(code rune) {
	d.t.Helper()
	d.do(tea.KeyPressMsg{Code: code})
}

func (d *driver) post(m store.Message) {
	d.chat.with(func() { d.chat.history = append(d.chat.history, m) })
	d.feed.events <- hub.Event{Kind: hub.MessagePosted, RoomID: 1, UserID: m.UserID, Message: m}
}

func (f *fakeChat) sentSoFar() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}
