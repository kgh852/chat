package ui

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store"
	"github.com/kgh852/chat/internal/text"
)

const retryAfter = 2 * time.Second

type Chat interface {
	Login(ctx context.Context, id sshd.Identity) (chat.Account, error)
	Register(ctx context.Context, id sshd.Identity, nickname string) (chat.Account, error)
	Rename(ctx context.Context, a chat.Account, nickname string) (chat.Account, error)
	Send(ctx context.Context, a chat.Account, roomID int64, body string) error
	History(ctx context.Context, roomID, beforeID int64) ([]store.Message, error)
	Rooms(ctx context.Context) ([]store.Room, error)
}

type Feed interface {
	Events() <-chan hub.Event
	Behind() bool
	Close()
}

type stage int

const (
	connecting stage = iota
	failed
	naming
	talking
	banned
)

type app struct {
	ctx       context.Context
	chat      Chat
	subscribe func(roomID int64) Feed
	id        sshd.Identity

	width, height int
	stage         stage
	account       chat.Account
	input         textinput.Model
	notice        string
	busy          bool

	rooms     []store.Room
	room      store.Room
	feed      Feed
	feedCtx   context.Context
	closeFeed func()
	log       messageLog
	loading   bool
	reloadDue bool
	arrived   []store.Message
	loads     int
	older     bool
}

type (
	loggedIn struct {
		account chat.Account
		err     error
	}
	entered struct {
		rooms []store.Room
		err   error
	}
	finished struct {
		typed   string
		account *chat.Account
		notice  string
		err     error
	}
	historyLoaded struct {
		feed Feed
		page []store.Message
		err  error
	}
	olderLoaded struct {
		load int
		page []store.Message
		err  error
	}
	fed struct {
		feed  Feed
		event hub.Event
	}
	reloadNow struct{ feed Feed }
)

func New(ctx context.Context, c Chat, subscribe func(roomID int64) Feed, id sshd.Identity) tea.Model {
	input := textinput.New()
	input.SetVirtualCursor(false)
	input.CharLimit = chat.MaxMessage
	input.KeyMap.Paste.SetEnabled(false)
	input.Focus()
	return &app{ctx: ctx, chat: c, subscribe: subscribe, id: id, input: input, closeFeed: func() {}}
}

func (a *app) Init() tea.Cmd {
	return a.login
}

func (a *app) login() tea.Msg {
	account, err := a.chat.Login(a.ctx, a.id)
	return loggedIn{account, err}
}

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	return a, a.update(msg)
}

func (a *app) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.resize(msg.Width, msg.Height)
	case tea.KeyPressMsg:
		return a.key(msg)
	case tea.PasteMsg:
		msg.Content = text.Clean(msg.Content, chat.MaxMessage)
		return a.edit(msg)
	case loggedIn:
		return a.onLogin(msg)
	case entered:
		return a.onEntered(msg)
	case finished:
		return a.onFinished(msg)
	case fed:
		return a.onEvent(msg)
	case historyLoaded:
		return a.onHistory(msg)
	case olderLoaded:
		a.onOlder(msg)
	case reloadNow:
		if msg.feed == a.feed {
			return a.reload()
		}
	}
	return nil
}

func (a *app) key(msg tea.KeyPressMsg) tea.Cmd {
	if msg.String() == "ctrl+c" {
		return tea.Quit
	}
	switch a.stage {
	case banned:
		return tea.Quit
	case failed:
		if msg.String() == "enter" {
			a.stage = connecting
			return a.login
		}
	case naming:
		if msg.String() == "enter" {
			return a.register()
		}
		a.notice = ""
		return a.edit(msg)
	case talking:
		return a.roomKey(msg)
	}
	return nil
}

func (a *app) edit(msg tea.Msg) tea.Cmd {
	if a.stage != naming && (a.stage != talking || a.account.Guest) {
		return nil
	}
	var cmd tea.Cmd
	a.input, cmd = a.input.Update(msg)
	return cmd
}

func (a *app) onLogin(msg loggedIn) tea.Cmd {
	a.busy = false
	switch {
	case msg.err == nil:
		a.account, a.notice = msg.account, ""
		return a.enter
	case errors.Is(msg.err, chat.ErrNotRegistered):
		a.startNaming()
	case errors.Is(msg.err, chat.ErrBanned):
		a.stage = banned
	case a.stage == naming:
		a.notice = explain(msg.err)
	default:
		a.stage = failed
	}
	return nil
}

func (a *app) enter() tea.Msg {
	rooms, err := a.chat.Rooms(a.ctx)
	return entered{rooms, err}
}

func (a *app) onEntered(msg entered) tea.Cmd {
	if msg.err != nil || len(msg.rooms) == 0 {
		a.stage = failed
		return nil
	}
	a.rooms, a.stage = msg.rooms, talking
	a.input.Reset()
	a.input.Prompt = "> "
	return a.openRoom(msg.rooms[0])
}

func (a *app) onFinished(msg finished) tea.Cmd {
	a.busy = false
	if errors.Is(msg.err, chat.ErrBanned) {
		a.closeFeed()
		a.stage = banned
		return nil
	}
	if msg.err != nil {
		a.notice = explain(msg.err)
		return nil
	}
	if msg.account != nil {
		a.account = *msg.account
	}
	a.notice = msg.notice
	a.forget(msg.typed)
	return nil
}

func explain(err error) string {
	switch {
	case errors.Is(err, store.ErrNicknameTaken):
		return "That nickname is taken."
	case errors.Is(err, chat.ErrNicknameInvalid):
		return "Use 2 to 16 letters, digits, - or _."
	case errors.Is(err, chat.ErrTooManyAccounts):
		return "Too many new accounts from your network. Try again in an hour."
	case errors.Is(err, chat.ErrTooFast):
		return "Too fast. Wait a few seconds."
	case errors.Is(err, chat.ErrReadOnly):
		return "Guests can only read."
	default:
		slog.Error("request failed", "error", err)
		return "Something went wrong. Try again."
	}
}

func (a *app) View() tea.View {
	lines, cursor := a.draw()
	v := tea.NewView(join(lines, a.width, a.height))
	v.AltScreen = true
	v.WindowTitle = "chat"
	if cursor != nil {
		cursor.X = min(cursor.X, max(a.width-1, 0))
		v.Cursor = cursor
	}
	return v
}

func (a *app) draw() ([]string, *tea.Cursor) {
	switch a.stage {
	case naming:
		return a.drawWelcome()
	case talking:
		return a.drawRoom()
	case banned:
		return []string{"This key is banned.", "", "Press any key to leave."}, nil
	case failed:
		return []string{"The server has a problem, press enter to try again."}, nil
	default:
		return []string{"Connecting..."}, nil
	}
}
