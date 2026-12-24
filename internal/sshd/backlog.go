package sshd

import (
	"bytes"
	"errors"
	"io"
	"sync"

	gossh "golang.org/x/crypto/ssh"
)

const mostWaitingBytes = 256 << 10

var errTooMuchInput = errors.New("input arrives faster than it is used")

type backlog struct {
	mu      sync.Mutex
	arrived *sync.Cond
	waiting bytes.Buffer
	end     error
}

func newBacklog() *backlog {
	b := &backlog{}
	b.arrived = sync.NewCond(&b.mu)
	return b
}

func (b *backlog) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.waiting.Len() == 0 && b.end == nil {
		b.arrived.Wait()
	}
	if b.waiting.Len() == 0 {
		return 0, b.end
	}
	return b.waiting.Read(p)
}

func (b *backlog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.waiting.Len()+len(p) > mostWaitingBytes {
		return 0, errTooMuchInput
	}
	b.arrived.Signal()
	return b.waiting.Write(p)
}

func (b *backlog) finish(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if errors.Is(err, errTooMuchInput) {
		b.waiting = bytes.Buffer{}
	}
	b.end = err
	b.arrived.Broadcast()
}

type drainedChannel struct {
	gossh.Channel
	input *backlog
}

func drain(channel gossh.Channel, flooded func()) drainedChannel {
	d := drainedChannel{Channel: channel, input: newBacklog()}
	go func() { _, _ = io.Copy(io.Discard, channel.Stderr()) }()
	go func() {
		_, err := io.CopyBuffer(struct{ io.Writer }{d.input}, struct{ io.Reader }{channel}, make([]byte, 4096))
		if err == nil {
			err = io.EOF
		}
		d.input.finish(err)
		if errors.Is(err, errTooMuchInput) {
			flooded()
		}
	}()
	return d
}

func (d drainedChannel) Read(p []byte) (int, error) {
	return d.input.Read(p)
}
