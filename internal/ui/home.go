package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/store"
)

const (
	homeHelp      = "↑↓ enter open   n new   j join   d direct   / command   ctrl+c quit"
	askHelp       = "enter ok   esc cancel"
	homeNameWidth = 42
	noLongerIn    = "You are no longer in that room."
)

type question struct {
	prompt string
	answer func(text, typed string) tea.Cmd
}

func (a *app) atHome() bool {
	return a.room.ID == 0
}

func (a *app) asking() bool {
	return a.question.answer != nil
}

func (a *app) goHome() tea.Cmd {
	return a.visit(store.Room{})
}

func (a *app) ask(prompt, start string, answer func(text, typed string) tea.Cmd) {
	a.question = question{prompt, answer}
	a.notice = ""
	a.input.Prompt = prompt
	a.setInput(start)
	a.resize(a.width, a.height)
}

func (a *app) stopAsking() {
	a.question = question{}
	a.setInput("")
}

func (a *app) setInput(value string) {
	a.input.SetValue(value)
	a.input.CursorEnd()
}

func (a *app) homeKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if a.asking() {
		return a.questionKey(key, msg)
	}
	switch key {
	case "up":
		a.pick = max(a.pick-1, 0)
	case "down":
		a.pick = min(a.pick+1, max(len(a.rooms)-1, 0))
	case "enter", "tab":
		if a.pick < len(a.rooms) {
			return a.visit(a.rooms[a.pick])
		}
	case "n", "ㅜ":
		a.ask("Room name: ", "", a.createRoom)
	case "j", "ㅓ":
		a.ask("Invite code: ", "", a.joinRoom)
	case "d", "ㅇ":
		a.ask("Nickname: ", "", a.openDirect)
	case "/":
		a.ask(roomPrompt, "/", func(_, typed string) tea.Cmd { return a.commandLine(typed) })
	}
	return nil
}

func (a *app) questionKey(key string, msg tea.KeyPressMsg) tea.Cmd {
	switch key {
	case "esc":
		a.notice = ""
		a.stopAsking()
		return nil
	case "enter":
		typed := a.input.Value()
		if a.busy || strings.TrimSpace(typed) == "" {
			return nil
		}
		return a.question.answer(typed, typed)
	}
	a.notice = ""
	return a.edit(msg)
}

func (a *app) drawHome() ([]string, *tea.Cursor) {
	lines := a.homeBody()
	if a.height >= fullChromeFrom {
		title := bold.Render("chat") + faint.Render("   "+a.account.Nickname)
		lines = append([]string{title, rule(a.width)}, append(lines, rule(a.width))...)
	}
	inputRow := len(lines)
	if !a.asking() {
		return cutAll(append(lines, "", a.homeStatus()), a.width), nil
	}
	cursor := a.input.Cursor()
	if cursor != nil {
		cursor.Y = inputRow
	}
	return cutAll(append(lines, a.input.View(), a.homeStatus()), a.width), cursor
}

func (a *app) homeStatus() string {
	switch {
	case a.notice != "":
		return a.notice
	case a.asking():
		return faint.Render(askHelp)
	default:
		return faint.Render(homeHelp)
	}
}

func (a *app) homeBody() []string {
	height := a.bodyHeight()
	menu := []string{"", "n  make a room", "j  join with an invite code", "d  start a direct chat"}
	var lines []string
	switch {
	case a.helping:
		lines = a.helpLines()
	case len(a.rooms) == 0:
		lines = append([]string{"You are not in any room yet."}, menu...)
	default:
		list, picked := a.listRooms(a.pick, homeNameWidth)
		lines = append(around(list, picked, max(height-len(menu), 1)), menu...)
	}
	body := make([]string, height)
	for i := range body {
		body[i] = at(lines, i)
	}
	return body
}

func (a *app) listRooms(marked, nameWidth int) (lines []string, line int) {
	for i, room := range a.rooms {
		if i == 0 && !room.Direct {
			lines = append(lines, faint.Render("rooms"))
		}
		if room.Direct && (i == 0 || !a.rooms[i-1].Direct) {
			lines = append(lines, faint.Render("direct"))
		}
		marker := "  "
		if i == marked {
			marker, line = "> ", len(lines)
		}
		if room.Unread > 0 {
			lines = append(lines, marker+fit(room.Name, nameWidth)+bold.Render(fmt.Sprintf("%2d", min(room.Unread, maxUnread))))
			continue
		}
		lines = append(lines, marker+cut(room.Name, nameWidth))
	}
	return lines, line
}

func around(lines []string, middle, height int) []string {
	first := max(min(middle-height/2, len(lines)-height), 0)
	return lines[first:min(first+height, len(lines))]
}
