package ui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/store"
)

const (
	roomsColumn     = 16
	onlineColumn    = 17
	roomNameWidth   = 11
	maxUnread       = 99
	switchPause     = 150 * time.Millisecond
	roomsFrom       = 50
	onlineFrom      = 72
	fullChromeFrom  = 8
	fullChrome      = 5
	smallChrome     = 2
	guestInput      = "Read-only. Create a key with: ssh-keygen -t ed25519"
	keysHelp        = "enter send   tab switch room   pgup history   /help   ctrl+c quit"
	columnSeparator = "│"
)

func (a *app) resize(width, height int) {
	a.width, a.height = width, height
	a.input.SetWidth(max(width-ansi.StringWidth(a.input.Prompt)-1, 1))
	a.log.resize(a.messageWidth(), a.bodyHeight())
}

func (a *app) messageWidth() int {
	width := a.width
	if a.width >= roomsFrom {
		width -= roomsColumn + len([]rune(columnSeparator))
	}
	if a.width >= onlineFrom {
		width -= onlineColumn + len([]rune(columnSeparator))
	}
	return max(width, 1)
}

func (a *app) bodyHeight() int {
	if a.height >= fullChromeFrom {
		return a.height - fullChrome
	}
	return max(a.height-smallChrome, 0)
}

func (a *app) openRoom(room store.Room) tea.Cmd {
	a.closeFeed()
	ctx, cancel := context.WithCancel(a.ctx)
	feed := a.subscribe(room.ID)
	context.AfterFunc(ctx, feed.Close)
	a.room, a.feed, a.feedCtx, a.closeFeed = room, feed, ctx, cancel
	a.log = messageLog{}
	a.loading, a.reloadDue, a.older = false, false, false
	a.resize(a.width, a.height)
	delete(a.unread, room.ID)
	a.online, a.lastBeat = nil, time.Time{}
	return tea.Batch(a.reload(), waitForEvent(ctx, feed), a.refreshPresence())
}

func waitForEvent(ctx context.Context, feed Feed) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case event := <-feed.Events():
			return fed{feed, event}
		}
	}
}

func (a *app) onEvent(msg fed) tea.Cmd {
	if msg.feed != a.feed {
		return nil
	}
	stale := false
	switch event := msg.event; event.Kind {
	case hub.MessagePosted:
		a.onMessage(event)
	case hub.UserBanned:
		if !a.account.Guest && event.UserID == a.account.UserID {
			a.throwOut()
			return nil
		}
	case hub.MessagesGone, hub.RoomsChanged:
		stale = true
	}
	next := waitForEvent(a.feedCtx, a.feed)
	if a.feed.Behind() || stale {
		return tea.Batch(a.reload(), next)
	}
	return next
}

func (a *app) onMessage(event hub.Event) {
	if event.RoomID != a.room.ID {
		if event.UserID != a.account.UserID {
			a.unread[event.RoomID]++
		}
		return
	}
	a.log.add(event.Message)
	if a.loading {
		a.arrived = append(a.arrived, event.Message)
	}
}

func (a *app) reload() tea.Cmd {
	if a.loading {
		a.reloadDue = true
		return nil
	}
	a.loading, a.arrived = true, nil
	feed, room, reach := a.feed, a.room.ID, int64(0)
	if a.log.offset > 0 {
		reach = a.log.oldest()
	}
	return a.read(func() tea.Msg {
		loaded := historyLoaded{feed: feed}
		if _, loaded.err = a.chat.Login(a.ctx, a.id); loaded.err != nil {
			return loaded
		}
		if loaded.rooms, loaded.err = a.chat.Rooms(a.ctx); loaded.err != nil {
			return loaded
		}
		loaded.page, loaded.err = a.historyBackTo(room, reach)
		return loaded
	})
}

func (a *app) historyBackTo(room, reach int64) ([]store.Message, error) {
	held, err := a.chat.History(a.ctx, room, 0)
	for err == nil && reach > 0 && len(held) > 0 && len(held) < maxHeld && held[0].ID > reach {
		var older []store.Message
		older, err = a.chat.History(a.ctx, room, held[0].ID)
		if len(older) == 0 {
			break
		}
		held = append(older, held...)
	}
	return held, err
}

func (a *app) read(query func() tea.Msg) tea.Cmd {
	ctx, wait := a.feedCtx, time.Until(a.readFrom)
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		select {
		case <-ctx.Done():
			return nil
		case a.reading <- struct{}{}:
		}
		defer func() { <-a.reading }()
		if ctx.Err() != nil {
			return nil
		}
		return query()
	}
}

func (a *app) onHistory(msg historyLoaded) tea.Cmd {
	if msg.feed != a.feed {
		return nil
	}
	a.loading = false
	if errors.Is(msg.err, chat.ErrBanned) {
		a.throwOut()
		return nil
	}
	if msg.err != nil {
		a.notice = explain(msg.err)
		feed := a.feed
		return tea.Tick(retryAfter, func(time.Time) tea.Msg { return reloadNow{feed} })
	}
	a.loads++
	a.rooms = msg.rooms
	a.older = false
	a.log.replace(append(msg.page, a.arrived...))
	a.arrived = nil
	if a.reloadDue {
		a.reloadDue = false
		return a.reload()
	}
	return nil
}

func (a *app) loadOlder() tea.Cmd {
	before := a.log.oldest()
	if a.older || a.loading || before == 0 {
		return nil
	}
	a.older = true
	load, room := a.loads, a.room.ID
	return a.read(func() tea.Msg {
		page, err := a.chat.History(a.ctx, room, before)
		return olderLoaded{load, page, err}
	})
}

func (a *app) onOlder(msg olderLoaded) {
	if msg.load != a.loads {
		return
	}
	a.older = false
	if msg.err != nil {
		a.notice = explain(msg.err)
		return
	}
	a.log.prepend(msg.page)
}

func (a *app) roomKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		return a.submit()
	case "tab":
		return a.nextRoom()
	case "pgup":
		if a.log.up() {
			return a.loadOlder()
		}
		return nil
	case "pgdown":
		a.log.down()
		return nil
	}
	a.notice = ""
	return a.edit(msg)
}

func (a *app) nextRoom() tea.Cmd {
	for i, room := range a.rooms {
		if room.ID == a.room.ID && len(a.rooms) > 1 {
			a.readFrom = time.Now().Add(switchPause)
			return a.openRoom(a.rooms[(i+1)%len(a.rooms)])
		}
	}
	return nil
}

func (a *app) submit() tea.Cmd {
	typed := a.input.Value()
	if a.busy || a.account.Guest || strings.TrimSpace(typed) == "" {
		return nil
	}
	if cmd, ok := ParseInput(typed); ok {
		return a.command(cmd, typed)
	}
	if a.draft.room != a.room.ID || a.draft.text != typed {
		a.draft = draft{a.room.ID, typed, rand.Text()}
	}
	account, sent := a.account, a.draft
	return a.start(func() finished {
		return finished{typed: typed, err: a.chat.Send(a.ctx, account, sent.room, sent.key, sent.text)}
	})
}

func (a *app) start(work func() finished) tea.Cmd {
	a.busy, a.notice = true, ""
	return func() tea.Msg { return work() }
}

func (a *app) forget(typed string) {
	a.draft = draft{}
	if rest, ok := strings.CutPrefix(a.input.Value(), typed); ok {
		a.input.SetValue(rest)
		a.input.CursorEnd()
	}
}

func (a *app) drawRoom() ([]string, *tea.Cursor) {
	var lines []string
	if a.height >= fullChromeFrom {
		lines = append(lines, cut(a.title(), a.width), rule(a.width))
	}
	lines = append(lines, a.body()...)
	if a.height >= fullChromeFrom {
		lines = append(lines, rule(a.width))
	}
	inputRow := len(lines)
	lines = append(lines, cut(a.inputLine(), a.width), cut(a.status(), a.width))
	cursor := a.input.Cursor()
	if a.account.Guest || cursor == nil {
		return lines, nil
	}
	cursor.Y = inputRow
	return lines, cursor
}

func (a *app) title() string {
	name := a.account.Nickname
	if a.account.Guest {
		name = "guest"
	}
	return bold.Render("# "+a.room.Name) + faint.Render("   "+name)
}

func (a *app) inputLine() string {
	if a.account.Guest {
		return guestInput
	}
	return a.input.View()
}

func (a *app) status() string {
	switch {
	case a.notice != "":
		return a.notice
	case a.log.unseen > 0:
		return bold.Render(fmt.Sprintf("%d new", a.log.unseen)) + faint.Render("   pgdn to catch up")
	default:
		return faint.Render(keysHelp)
	}
}

func (a *app) body() []string {
	messages, rooms, online := a.log.visible(), a.roomLines(), a.onlineLines()
	width := a.messageWidth()
	separator := faint.Render(columnSeparator)
	lines := make([]string, a.bodyHeight())
	for i := range lines {
		line := fit(at(messages, i), width)
		if a.width >= roomsFrom {
			line = fit(at(rooms, i), roomsColumn) + separator + line
		}
		if a.width >= onlineFrom {
			line += separator + fit(at(online, i), onlineColumn)
		}
		lines[i] = line
	}
	return lines
}

func (a *app) roomLines() []string {
	lines := []string{faint.Render("rooms")}
	for _, room := range a.rooms {
		marker := "  "
		if room.ID == a.room.ID {
			marker = "> "
		}
		if count := a.unread[room.ID]; count > 0 {
			lines = append(lines, marker+fit(room.Name, roomNameWidth)+bold.Render(fmt.Sprintf("%2d", min(count, maxUnread))))
			continue
		}
		lines = append(lines, marker+room.Name)
	}
	return lines
}

func at(lines []string, i int) string {
	if i >= len(lines) {
		return ""
	}
	return lines[i]
}
