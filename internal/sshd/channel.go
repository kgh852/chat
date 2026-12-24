package sshd

import (
	"context"
	"sync"
	"time"

	"charm.land/ssh"
	gossh "golang.org/x/crypto/ssh"
)

const (
	mostRequestBytes = 1024
	mostVariables    = 8
)

type sessionContext struct {
	ssh.Context
	life    context.Context
	started chan struct{}
	ended   chan struct{}
	start   sync.Once
	end     sync.Once
}

func newSessionContext(conn ssh.Context) (*sessionContext, context.CancelFunc) {
	life, cancel := context.WithCancel(conn)
	return &sessionContext{
		Context: conn,
		life:    life,
		started: make(chan struct{}),
		ended:   make(chan struct{}),
	}, cancel
}

func (c *sessionContext) Deadline() (time.Time, bool) { return c.life.Deadline() }

func (c *sessionContext) Done() <-chan struct{} { return c.life.Done() }

func (c *sessionContext) Err() error { return c.life.Err() }

func (c *sessionContext) screenStarted() { c.start.Do(func() { close(c.started) }) }

func (c *sessionContext) screenEnded() { c.end.Do(func() { close(c.ended) }) }

func (c *sessionContext) waitForScreen() {
	select {
	case <-c.started:
		<-c.ended
	default:
	}
}

type filteredChannel struct {
	gossh.NewChannel
	flooded func()
}

func (c filteredChannel) Accept() (gossh.Channel, <-chan *gossh.Request, error) {
	channel, requests, err := c.NewChannel.Accept()
	if err != nil {
		return nil, nil, err
	}
	allowed := make(chan *gossh.Request)
	go func() {
		defer close(allowed)
		variables := 0
		for request := range requests {
			if !allowedRequest(request, &variables) {
				_ = request.Reply(false, nil)
				continue
			}
			allowed <- request
		}
	}()
	return drain(channel, c.flooded), allowed, nil
}

func allowedRequest(request *gossh.Request, variables *int) bool {
	if len(request.Payload) > mostRequestBytes {
		return false
	}
	switch request.Type {
	case "pty-req", "window-change", "shell", "exec", "subsystem":
		return true
	case "env":
		if *variables == mostVariables || !knownVariable(request.Payload) {
			return false
		}
		*variables++
		return true
	default:
		return false
	}
}

func knownVariable(payload []byte) bool {
	var variable struct{ Name, Value string }
	if err := gossh.Unmarshal(payload, &variable); err != nil {
		return false
	}
	switch variable.Name {
	case "COLORTERM", "NO_COLOR", "TERM_PROGRAM", "TERM_PROGRAM_VERSION":
		return true
	default:
		return false
	}
}
