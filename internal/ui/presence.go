package ui

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	presenceEvery = 5 * time.Second
	beatEvery     = 15 * time.Second
	leaveTimeout  = 2 * time.Second
)

type (
	presenceDue  struct{}
	onlineLoaded struct {
		room  int64
		names []string
		err   error
	}
)

func presenceTick() tea.Cmd {
	return tea.Tick(presenceEvery, func(time.Time) tea.Msg { return presenceDue{} })
}

func (a *app) refreshPresence() tea.Cmd {
	account, room := a.account, a.room.ID
	beat := !account.Guest && time.Since(a.lastBeat) >= beatEvery
	if beat {
		a.lastBeat = time.Now()
	}
	return a.read(func() tea.Msg {
		if beat {
			if err := a.chat.Beat(a.ctx, account, a.session, room); err != nil {
				return onlineLoaded{room: room, err: err}
			}
		}
		names, err := a.chat.Online(a.ctx, room)
		return onlineLoaded{room, names, err}
	})
}

func (a *app) leave() {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), leaveTimeout)
	defer cancel()
	_ = a.chat.Leave(ctx, a.session)
}

func (a *app) onlineLines() []string {
	lines := []string{faint.Render(fmt.Sprintf("online %d", len(a.online)))}
	return append(lines, a.online...)
}
