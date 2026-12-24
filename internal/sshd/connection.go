package sshd

import (
	"net"
	"sync"
	"time"
)

const mostRefusedSessions = 20

type connectionKey struct{}

type connection struct {
	net.Conn
	release func()
	unused  time.Duration
	mu      sync.Mutex
	timer   *time.Timer
	open    int
	refused int
	closed  bool
}

func track(conn net.Conn, release func(), handshake, unused time.Duration) *connection {
	c := &connection{Conn: conn, release: release, unused: unused}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timer = time.AfterFunc(handshake+unused, func() { _ = c.Close() })
	return c
}

func (c *connection) Close() error {
	c.mu.Lock()
	c.closed = true
	c.timer.Stop()
	c.mu.Unlock()
	c.release()
	return c.Conn.Close()
}

func (c *connection) sessionOpened() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open++
	c.timer.Stop()
}

func (c *connection) sessionClosed() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open--
	if c.open == 0 && !c.closed {
		c.timer.Reset(c.unused)
	}
}

func (c *connection) refuse() (tooMany bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refused++
	return c.refused > mostRefusedSessions
}
