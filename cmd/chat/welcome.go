package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/sshd"
)

type welcome struct{}

func newWelcome(context.Context, sshd.Identity) tea.Model { return welcome{} }

func (welcome) Init() tea.Cmd { return nil }

func (m welcome) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && (key.String() == "ctrl+c" || key.String() == "q") {
		return m, tea.Quit
	}
	return m, nil
}

func (welcome) View() tea.View {
	v := tea.NewView("Terminal chat\n\nNot open yet. Press q to leave.")
	v.AltScreen = true
	return v
}
