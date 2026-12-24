package sshd

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

const (
	connectionsPerSession = 2
	rateWindow            = time.Minute
	ipv6PrefixBits        = 64
)

type Limits struct {
	SessionsPerIP             int
	SessionsPerPod            int
	ConnectionsPerIPPerMinute int
	HandshakeTimeout          time.Duration
	KeepaliveEvery            time.Duration
	KeepaliveReply            time.Duration
	MaxColumns                int
	MaxRows                   int
}

func DefaultLimits() Limits {
	return Limits{
		SessionsPerIP:             5,
		SessionsPerPod:            200,
		ConnectionsPerIPPerMinute: 20,
		HandshakeTimeout:          10 * time.Second,
		KeepaliveEvery:            30 * time.Second,
		KeepaliveReply:            15 * time.Second,
		MaxColumns:                300,
		MaxRows:                   100,
	}
}

type limiter struct {
	limits      Limits
	now         func() time.Time
	mu          sync.Mutex
	connections usage
	sessions    usage
	recent      map[netip.Addr]int
	windowStart time.Time
}

type usage struct {
	total int
	perIP map[netip.Addr]int
}

func newLimiter(limits Limits) *limiter {
	return &limiter{
		limits:      limits,
		now:         time.Now,
		connections: usage{perIP: map[netip.Addr]int{}},
		sessions:    usage{perIP: map[netip.Addr]int{}},
		recent:      map[netip.Addr]int{},
	}
}

func (l *limiter) connect(addr netip.Addr) (release func(), ok bool) {
	client := clientPrefix(addr)
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := l.now(); now.Sub(l.windowStart) >= rateWindow {
		l.windowStart = now
		clear(l.recent)
	}
	if l.recent[client] >= l.limits.ConnectionsPerIPPerMinute {
		return nil, false
	}
	release, ok = l.take(&l.connections, client,
		connectionsPerSession*l.limits.SessionsPerIP, connectionsPerSession*l.limits.SessionsPerPod)
	if ok {
		l.recent[client]++
	}
	return release, ok
}

func (l *limiter) openSession(addr netip.Addr) (release func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.take(&l.sessions, clientPrefix(addr), l.limits.SessionsPerIP, l.limits.SessionsPerPod)
}

func (l *limiter) take(u *usage, client netip.Addr, perIP, total int) (release func(), ok bool) {
	if u.total >= total || u.perIP[client] >= perIP {
		return nil, false
	}
	u.total++
	u.perIP[client]++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		u.total--
		u.perIP[client]--
		if u.perIP[client] == 0 {
			delete(u.perIP, client)
		}
	}), true
}

func clientPrefix(addr netip.Addr) netip.Addr {
	if !addr.Is6() {
		return addr
	}
	prefix, err := addr.WithZone("").Prefix(ipv6PrefixBits)
	if err != nil {
		return addr
	}
	return prefix.Addr()
}

type countedConn struct {
	net.Conn
	release func()
}

func (c countedConn) Close() error {
	c.release()
	return c.Conn.Close()
}

func (l *limiter) openSessions() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sessions.total
}

func (i Identity) Client() string {
	return clientPrefix(i.Remote).String()
}
