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
	online   []string
	done     []string
	left     chan struct{}
}

func (f *fakeChat) act(what string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.done = append(f.done, what)
	return f.sendErr
}

func (f *fakeChat) CreateRoom(_ context.Context, _ chat.Account, name string) error {
	return f.act("room " + name)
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

func (f *fakeChat) Beat(_ context.Context, a chat.Account, _ string, roomID int64) error {
	return f.act(fmt.Sprintf("beat %s %d", a.Nickname, roomID))
}

func (f *fakeChat) Online(context.Context, int64) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.online, nil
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

func (f *fakeChat) History(_ context.Context, _, beforeID int64) ([]store.Message, error) {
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

func (f *fakeChat) Rooms(context.Context) ([]store.Room, error) {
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
	f.rooms = append([]store.Room{{ID: 1, Name: "lobby"}}, f.rooms...)
	feed := &fakeFeed{events: make(chan hub.Event, 1000)}
	subscribe := func(int64) Feed { return feed }
	d := &driver{t: t, chat: f, feed: feed, queue: make(chan tea.Msg, 1000)}
	d.model = New(t.Context(), f, subscribe, sshd.Identity{Fingerprint: "SHA256:x", LoginName: "mina"})
	d.run(d.model.Init())
	d.do(tea.WindowSizeMsg{Width: 80, Height: 24})
	return d
}

func inRoom(t *testing.T, f *fakeChat) *driver {
	t.Helper()
	if !f.account.Guest {
		f.account = chat.Account{UserID: 1, Nickname: "mina", Admin: f.account.Admin}
	}
	d := newDriver(t, f)
	d.until("room opened", func() bool { return d.shows("# lobby") })
	if n := len(f.history); n > 0 {
		d.until("history shown", func() bool { return d.shows(f.history[n-1].Body) })
	}
	return d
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
