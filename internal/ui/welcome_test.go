package ui

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
)

func TestNewKeyPicksNickname(t *testing.T) {
	f := &fakeChat{loginErr: chat.ErrNotRegistered}
	f.register = func(name string) error {
		if name == "mina" {
			return store.ErrNicknameTaken
		}
		return nil
	}
	d := newDriver(t, f)
	d.until("nickname suggested", func() bool { return d.shows("Pick a nickname: mina") })
	d.press(tea.KeyEnter)
	d.until("refusal", func() bool { return d.shows("That nickname is taken.") })
	if !d.shows("Pick a nickname: mina") {
		t.Errorf("input lost:\n%s", d.screen())
	}
	d.typeText("2")
	d.press(tea.KeyEnter)
	d.until("room", func() bool { return d.shows("make a room") })
}

func TestNicknameErrorsAreExplained(t *testing.T) {
	for err, want := range map[error]string{
		chat.ErrNicknameInvalid:  "Use 2 to 16 letters, digits, - or _.",
		chat.ErrTooManyAccounts:  "Too many new accounts from your network. Try again in an hour.",
		errors.New("tcp secret"): "Something went wrong. Try again.",
	} {
		d := newDriver(t, &fakeChat{loginErr: chat.ErrNotRegistered, register: func(string) error { return err }})
		d.until("form", func() bool { return d.shows("Pick a nickname") })
		d.press(tea.KeyEnter)
		d.until(want, func() bool { return d.shows(want) })
	}
}

func TestKnownKeySkipsWelcome(t *testing.T) {
	d := inRoom(t, &fakeChat{})
	if d.shows("Pick a nickname") {
		t.Error("asked again")
	}
}

func TestBannedSeesReasonAndLeaves(t *testing.T) {
	d := newDriver(t, &fakeChat{loginErr: chat.ErrBanned})
	d.until("reason", func() bool { return d.shows("This key is banned.") })
	d.press(tea.KeyEnter)
	d.until("left", func() bool { return d.exited })
}

func TestLoginCanBeRetried(t *testing.T) {
	f := &fakeChat{loginErr: errors.New("down")}
	d := newDriver(t, f)
	d.until("error", func() bool { return d.shows("press enter to try again") })
	f.with(func() { f.loginErr = nil })
	d.press(tea.KeyEnter)
	d.until("room", func() bool { return d.shows("make a room") })
}

func TestCtrlCLeavesEveryScreen(t *testing.T) {
	for name, f := range map[string]*fakeChat{
		"welcome": {loginErr: chat.ErrNotRegistered},
		"room":    {},
		"error":   {loginErr: errors.New("down")},
	} {
		d := newDriver(t, f)
		d.settle()
		d.do(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		d.until(name+" left", func() bool { return d.exited })
	}
}

func TestEnterTwiceEntersOnce(t *testing.T) {
	f := &fakeChat{loginErr: chat.ErrNotRegistered, register: func(string) error { return nil }}
	d := newDriver(t, f)
	d.until("form", func() bool { return d.shows("Pick a nickname") })
	slow := &slowRooms{fakeChat: f, release: make(chan struct{})}
	d.model.(*app).chat = slow
	d.press(tea.KeyEnter)
	d.settle()
	if slow.asked.Load() != 1 {
		t.Fatal("not entering yet")
	}
	d.press(tea.KeyEnter)
	d.settle()
	close(slow.release)
	d.until("room", func() bool { return d.shows("make a room") })
	d.settle()
	if n := slow.registered.Load(); n != 1 {
		t.Errorf("registered %d times", n)
	}
}

type slowRooms struct {
	*fakeChat
	release    chan struct{}
	asked      atomic.Int64
	registered atomic.Int64
}

func (s *slowRooms) Rooms(ctx context.Context, a chat.Account) ([]store.Room, error) {
	s.asked.Add(1)
	<-s.release
	return s.fakeChat.Rooms(ctx, a)
}

func (s *slowRooms) Register(ctx context.Context, id sshd.Identity, nickname string) (chat.Account, error) {
	s.registered.Add(1)
	return s.fakeChat.Register(ctx, id, nickname)
}

func TestWithoutAKeyOnlyInstructions(t *testing.T) {
	f := &fakeChat{account: chat.Account{Guest: true}}
	d := newDriver(t, f)
	d.until("instructions", func() bool { return d.shows("ssh-keygen -t ed25519") })
	d.typeText("nzz")
	d.settle()
	if d.shows("lobby") || d.shows("zz") || len(f.done) != 0 {
		t.Errorf("a guest got in, did %q:\n%s", f.done, d.screen())
	}
	d.press(tea.KeyEnter)
	d.until("left", func() bool { return d.exited })
}
