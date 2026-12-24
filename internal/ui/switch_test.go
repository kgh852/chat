package ui

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/kgh852/chat/internal/chat"
	"github.com/kgh852/chat/internal/store"
)

type countingChat struct {
	*fakeChat
	slow    time.Duration
	running atomic.Int64
	most    atomic.Int64
	loads   atomic.Int64
}

func (c *countingChat) query() func() {
	now := c.running.Add(1)
	for most := c.most.Load(); now > most && !c.most.CompareAndSwap(most, now); most = c.most.Load() {
	}
	time.Sleep(c.slow)
	return func() { c.running.Add(-1) }
}

func (c *countingChat) History(ctx context.Context, room, before int64) ([]store.Message, error) {
	defer c.query()()
	c.loads.Add(1)
	return c.fakeChat.History(ctx, room, before)
}

func (c *countingChat) Online(ctx context.Context, room int64) ([]string, error) {
	defer c.query()()
	return c.fakeChat.Online(ctx, room)
}

func TestHoldingTabDoesNotFloodPostgres(t *testing.T) {
	f := &fakeChat{account: chat.Account{Guest: true}, rooms: []store.Room{{ID: 2, Name: "dev"}, {ID: 3, Name: "random"}}}
	d := inRoom(t, f)
	d.settle()
	counting := &countingChat{fakeChat: f, slow: 5 * time.Millisecond}
	d.model.(*app).chat = counting
	for i := range 301 {
		d.press(tea.KeyTab)
		if want := []string{"# dev", "# random", "# lobby"}[i%3]; !d.shows(want) {
			t.Fatalf("tab %d does not show %s at once", i, want)
		}
	}
	f.with(func() { f.history = numbered(3) })
	d.until("the last room loads", func() bool { return d.shows(fmt.Sprint(numbered(3)[2].Body)) })
	d.settle()
	if loads := counting.loads.Load(); loads > 3 {
		t.Errorf("%d history queries for one held key", loads)
	}
	if most := counting.most.Load(); most > 1 {
		t.Errorf("%d queries at once from one session", most)
	}
}
