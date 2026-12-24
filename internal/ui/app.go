package ui

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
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
	Send(ctx context.Context, a chat.Account, roomID int64, key, body string) error
	History(ctx context.Context, roomID, beforeID int64) ([]store.Message, error)
	Rooms(ctx context.Context) ([]store.Room, error)
	CreateRoom(ctx context.Context, a chat.Account, name string) error
	DeleteLast(ctx context.Context, a chat.Account, roomID int64, nickname string, count int) error
	Ban(ctx context.Context, a chat.Account, nickname string) error
	Unban(ctx context.Context, a chat.Account, nickname string) error
	Beat(ctx context.Context, a chat.Account, sessionID string, roomID int64) error
	Leave(ctx context.Context, sessionID string) error
	Online(ctx context.Context, roomID int64) ([]string, error)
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

type draft struct {
	room int64
	text string
	key  string
}

type app struct {
	ctx       context.Context
	chat      Chat
	subscribe func(roomID int64) Feed
	id        sshd.Identity
	session   string

	width, height int
	stage         stage
	account       chat.Account
	input         textinput.Model
	notice        string
	busy          bool
	draft         draft

	rooms     []store.Room
	room      store.Room
	feed      Feed
	feedCtx   context.Context
	closeFeed func()
	reading   chan struct{}
	readFrom  time.Time
	log       messageLog
	loading   bool
	reloadDue bool
	arrived   []store.Message
	loads     int
	older     bool
	unread    map[int64]int
	online    []string
	lastBeat  time.Time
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
		feed  Feed
		page  []store.Message
		rooms []store.Room
		err   error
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
	return &app{
		ctx: ctx, chat: c, subscribe: subscribe, id: id, session: rand.Text(),
		input: input, closeFeed: func() {}, reading: make(chan struct{}, 1), unread: map[int64]int{},
	}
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
	case onlineLoaded:
		if msg.room == a.room.ID && msg.err == nil {
			a.online = msg.names
		}
	case presenceDue:
		if a.stage == talking {
			return tea.Batch(a.refreshPresence(), presenceTick())
		}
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
		a.account, a.notice, a.stage = msg.account, "", connecting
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
	context.AfterFunc(a.ctx, a.leave)
	return tea.Batch(a.openRoom(msg.rooms[0]), presenceTick())
}

func (a *app) onFinished(msg finished) tea.Cmd {
	a.busy = false
	if errors.Is(msg.err, chat.ErrBanned) {
		a.throwOut()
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

func (a *app) throwOut() {
	a.closeFeed()
	a.stage = banned
	go a.leave()
}

func explain(err error) string {
	switch {
	case errors.Is(err, store.ErrNicknameTaken):
		return "That nickname is taken."
	case errors.Is(err, chat.ErrNicknameInvalid):
		return "Use 2 to 16 letters, digits, - or _."
	case errors.Is(err, chat.ErrTooManyAccounts):
		return "Too many new accounts from your network. Try again in an hour."
	case errors.Is(err, chat.ErrRenamedRecently):
		return "You can change your nickname once an hour."
	case errors.Is(err, chat.ErrEmpty):
		return "That message is empty."
	case errors.Is(err, chat.ErrTooFast):
		return "Too fast. Wait a few seconds."
	case errors.Is(err, chat.ErrReadOnly):
		return "Guests can only read."
	case errors.Is(err, chat.ErrNotAdmin):
		return "Only admins can do that."
	case errors.Is(err, chat.ErrAdminBan):
		return "Admins cannot be banned."
	case errors.Is(err, chat.ErrRoomName):
		return "Use 2 to 20 of a-z, 0-9 and -."
	case errors.Is(err, store.ErrRoomExists):
		return "That room already exists."
	case errors.Is(err, store.ErrNotFound):
		return "No such nickname."
	default:
		slog.Error("request failed", "error", err)
		return "Something went wrong. Try again."
	}
}

func (a *app) View() tea.View {
	lines, cursor := a.draw()
	v := tea.NewView(strings.Join(lines[:min(len(lines), max(a.height, 0))], "\n"))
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
		lines, cursor := a.drawWelcome()
		return cutAll(lines, a.width), cursor
	case talking:
		return a.drawRoom()
	case banned:
		return cutAll([]string{"This key is banned.", "", "Press any key to leave."}, a.width), nil
	case failed:
		return cutAll([]string{"The server has a problem, press enter to try again."}, a.width), nil
	default:
		return cutAll([]string{"Connecting..."}, a.width), nil
	}
}
