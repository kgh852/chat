package sshd

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestScreenContextEndsWithTheScreen(t *testing.T) {
	ended := make(chan struct{})
	p := newProbe()
	_, addr := start(t, DefaultLimits(), func(ctx context.Context, id Identity) tea.Model {
		context.AfterFunc(ctx, func() { close(ended) })
		return p.screen(ctx, id)
	})
	client := dial(t, addr)
	term := mustOpen(t, client)
	_, _ = term.in.Write([]byte("q"))
	closed(t, "context ended while the connection stays open", ended)
}
