package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/store"
)

const (
	roomsColumn     = 16
	onlineColumn    = 17
	roomsFrom       = 50
	onlineFrom      = 72
	fullChromeFrom  = 8
	fullChrome      = 5
	smallChrome     = 2
	guestInput      = "Read-only. Create a key with: ssh-keygen -t ed25519"
	keysHelp        = "enter send   tab switch room   pgup history   /help   ctrl+c quit"
	unknownCommand  = "Unknown command. Try /help"
	userCommands    = "/nick name"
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
	return tea.Batch(a.reload(), waitForEvent(ctx, feed))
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
	if msg.event.Kind == hub.MessagePosted {
		a.log.add(msg.event.Message)
		if a.loading {
			a.arrived = append(a.arrived, msg.event.Message)
		}
	}
	next := waitForEvent(a.feedCtx, a.feed)
	if a.feed.Behind() {
		return tea.Batch(a.reload(), next)
	}
	return next
}

func (a *app) reload() tea.Cmd {
	if a.loading {
		a.reloadDue = true
		return nil
	}
	a.loading, a.arrived = true, nil
	feed, room := a.feed, a.room.ID
	return func() tea.Msg {
		page, err := a.chat.History(a.ctx, room, 0)
		return historyLoaded{feed, page, err}
	}
}

func (a *app) onHistory(msg historyLoaded) tea.Cmd {
	if msg.feed != a.feed {
		return nil
	}
	a.loading = false
	if msg.err != nil {
		a.notice = explain(msg.err)
		feed := a.feed
		return tea.Tick(retryAfter, func(time.Time) tea.Msg { return reloadNow{feed} })
	}
	a.loads++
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
	return func() tea.Msg {
		page, err := a.chat.History(a.ctx, room, before)
		return olderLoaded{load, page, err}
	}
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
	account, room := a.account, a.room.ID
	return a.start(func() finished {
		return finished{typed: typed, err: a.chat.Send(a.ctx, account, room, typed)}
	})
}

func (a *app) command(cmd Command, typed string) tea.Cmd {
	switch {
	case cmd.Name == "help":
		a.notice = userCommands
		a.forget(typed)
		return nil
	case cmd.Name == "nick" && len(cmd.Args) == 1:
		account := a.account
		return a.start(func() finished {
			renamed, err := a.chat.Rename(a.ctx, account, cmd.Args[0])
			return finished{typed: typed, account: &renamed, notice: fmt.Sprintf("You are now %s.", renamed.Nickname), err: err}
		})
	default:
		a.notice = unknownCommand
		return nil
	}
}

func (a *app) start(work func() finished) tea.Cmd {
	a.busy, a.notice = true, ""
	return func() tea.Msg { return work() }
}

func (a *app) forget(typed string) {
	if rest, ok := strings.CutPrefix(a.input.Value(), typed); ok {
		a.input.SetValue(rest)
		a.input.CursorEnd()
	}
}

func (a *app) drawRoom() ([]string, *tea.Cursor) {
	var lines []string
	if a.height >= fullChromeFrom {
		lines = append(lines, a.title(), rule(a.width))
	}
	lines = append(lines, a.body()...)
	if a.height >= fullChromeFrom {
		lines = append(lines, rule(a.width))
	}
	inputRow := len(lines)
	lines = append(lines, a.inputLine(), a.status())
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
	messages, rooms, online := a.log.visible(), a.roomLines(), []string{faint.Render("online")}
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
