package ui

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/store"
)

const (
	presenceEvery = 5 * time.Second
	beatEvery     = 15 * time.Second
	leaveTimeout  = 2 * time.Second
)

type (
	presenceDue  struct{}
	peopleLoaded struct {
		room   int64
		people []store.Person
		beaten bool
		err    error
	}
)

func presenceTick() tea.Cmd {
	return tea.Tick(presenceEvery, func(time.Time) tea.Msg { return presenceDue{} })
}

func (a *app) refreshPresence() tea.Cmd {
	account, room := a.account, a.room.ID
	beat := time.Since(a.lastBeat) >= beatEvery
	return a.read(func() tea.Msg {
		if beat {
			if err := a.chat.Beat(a.ctx, account, a.session); err != nil {
				return peopleLoaded{room: room, err: err}
			}
		}
		if room == 0 {
			return peopleLoaded{beaten: beat}
		}
		people, err := a.chat.People(a.ctx, account, room)
		return peopleLoaded{room, people, beat, err}
	})
}

func (a *app) leave() {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(a.ctx), leaveTimeout)
	defer cancel()
	_ = a.chat.Leave(ctx, a.session)
}

func (a *app) peopleLines() []string {
	online := 0
	names := make([]string, 0, len(a.people))
	for _, person := range a.people {
		if person.Online {
			online++
			names = append(names, person.Nickname)
			continue
		}
		names = append(names, faint.Render(person.Nickname))
	}
	return append([]string{faint.Render(fmt.Sprintf("online %d/%d", online, len(a.people)))}, names...)
}
