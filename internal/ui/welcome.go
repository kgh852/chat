package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/chat"
)

const nicknamePrompt = "Pick a nickname: "

func (a *app) startNaming() {
	a.stage = naming
	a.input.Prompt = nicknamePrompt
	a.input.SetValue(chat.SuggestNickname(a.id.LoginName))
	a.input.CursorEnd()
	a.resize(a.width, a.height)
}

func (a *app) register() tea.Cmd {
	if a.busy {
		return nil
	}
	a.busy, a.notice = true, ""
	nickname := strings.TrimSpace(a.input.Value())
	return func() tea.Msg {
		account, err := a.chat.Register(a.ctx, a.id, nickname)
		return loggedIn{account, err}
	}
}

func (a *app) drawWelcome() ([]string, *tea.Cursor) {
	lines := []string{
		bold.Render("Terminal chat"),
		"",
		a.input.View(),
		a.notice,
		"Your SSH key is your account. No password.",
		"",
		faint.Render("enter continue   ctrl+c quit"),
	}
	inputRow := 2
	if a.height < len(lines) {
		lines, inputRow = lines[inputRow:], 0
	}
	cursor := a.input.Cursor()
	if cursor != nil {
		cursor.Y = inputRow
	}
	return lines, cursor
}

func (a *app) drawKeyless() []string {
	return cutAll([]string{
		bold.Render("Terminal chat"),
		"",
		"You need an SSH key to come in. Make one on your computer:",
		"",
		"    ssh-keygen -t ed25519",
		"",
		"Then run the same ssh command again.",
		"",
		faint.Render("enter leave"),
	}, a.width)
}
