package ui

import (
	"context"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/hub"
	"github.com/kgh852/chat/internal/store"
)

const quitTimeout = 500 * time.Millisecond

type readSaved struct{ read map[int64]int64 }

func (a *app) roomIndex(id int64) int {
	return slices.IndexFunc(a.rooms, func(r store.Room) bool { return r.ID == id })
}

func (a *app) countUnread(event hub.Event) (known bool) {
	i := a.roomIndex(event.RoomID)
	if i < 0 {
		return false
	}
	if event.UserID != a.account.UserID {
		a.rooms[i].Unread++
		a.touched[event.RoomID] = true
	}
	return true
}

func (a *app) setRooms(fresh []store.Room) {
	picked := int64(0)
	if a.pick < len(a.rooms) {
		picked = a.rooms[a.pick].ID
	}
	for i := range fresh {
		id := fresh[i].ID
		if old := a.roomIndex(id); old >= 0 && a.touched[id] {
			fresh[i].Unread = max(fresh[i].Unread, a.rooms[old].Unread)
		}
		if id == a.room.ID {
			fresh[i].Unread = 0
		}
	}
	a.rooms = fresh
	if i := a.roomIndex(picked); i >= 0 {
		a.pick = i
	}
	a.pick = min(a.pick, max(len(a.rooms)-1, 0))
}

func (a *app) noteRead() {
	if a.atHome() || a.log.offset > 0 {
		return
	}
	if newest := a.log.newest(); newest > a.saved[a.room.ID] {
		a.unsaved[a.room.ID] = newest
	}
}

func (a *app) saveRead(ctx context.Context, read map[int64]int64) error {
	for room, id := range read {
		if err := a.chat.MarkRead(ctx, a.account, room, id); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) onReadSaved(read map[int64]int64) {
	for room, id := range read {
		a.saved[room] = max(a.saved[room], id)
		if a.unsaved[room] <= id {
			delete(a.unsaved, room)
		}
	}
}

func (a *app) saveSoon() tea.Cmd {
	a.noteRead()
	if len(a.unsaved) == 0 {
		return nil
	}
	read := maps.Clone(a.unsaved)
	return a.read(func() tea.Msg {
		if a.saveRead(a.ctx, read) != nil {
			return nil
		}
		return readSaved{read}
	})
}

func (a *app) quit() tea.Cmd {
	if a.stage != talking {
		return tea.Quit
	}
	a.noteRead()
	read := maps.Clone(a.unsaved)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, quitTimeout)
		defer cancel()
		_ = a.saveRead(ctx, read)
		return tea.Quit()
	}
}
