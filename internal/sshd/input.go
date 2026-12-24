package sshd

import (
	"context"
	"errors"
	"io"
	"sync/atomic"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

const mostUndecodedBytes = 128 << 10

var errEndlessInput = errors.New("input never completed a key or a paste")

type meteredReader struct {
	source    io.Reader
	undecoded atomic.Int64
}

func (r *meteredReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	if r.undecoded.Add(int64(n)) > mostUndecodedBytes {
		return 0, errEndlessInput
	}
	return n, err
}

func forwardInput(ctx context.Context, source io.Reader, term string, send func(tea.Msg)) error {
	metered := &meteredReader{source: source}
	events := make(chan uv.Event)
	ended := make(chan error, 1)
	go func() { ended <- uv.NewTerminalReader(metered, term).StreamEvents(ctx, events) }()
	for {
		select {
		case err := <-ended:
			return err
		case event := <-events:
			metered.undecoded.Store(0)
			send(event)
		}
	}
}
