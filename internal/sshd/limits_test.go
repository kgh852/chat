package sshd

import (
	"io"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func TestSessionLimitCountsChannels(t *testing.T) {
	_, addr := start(t, DefaultLimits(), newProbe().screen)
	shared := dial(t, addr)
	first := mustOpen(t, shared)
	for range 4 {
		mustOpen(t, shared)
	}
	if _, err := openTerminal(shared, 80, 24); err == nil {
		t.Error("sixth session accepted on the shared connection")
	}
	other := dial(t, addr)
	if _, err := openTerminal(other, 80, 24); err == nil {
		t.Error("sixth session accepted on a new connection")
	}
	_ = first.Close()
	eventually(t, "slot freed", func() bool {
		_, err := openTerminal(other, 80, 24)
		return err == nil
	})
}

func TestStuckWindowChangesDoNotHoldTheSlot(t *testing.T) {
	limits := DefaultLimits()
	limits.SessionsPerIP = 1
	_, addr := start(t, limits, newProbe().screen)
	client := dial(t, addr)
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.RequestPty("xterm", 24, 80, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		_ = session.WindowChange(30, 90)
	}
	_ = client.Close()
	eventually(t, "slot freed", func() bool {
		again, err := gossh.Dial("tcp", addr, clientConfig(gossh.PublicKeys(newSigner(t))))
		if err != nil {
			return false
		}
		defer func() { _ = again.Close() }()
		_, err = openTerminal(again, 80, 24)
		return err == nil
	})
}

func TestPodSessionLimit(t *testing.T) {
	limits := DefaultLimits()
	limits.SessionsPerPod = 1
	_, addr := start(t, limits, newProbe().screen)
	client := dial(t, addr)
	mustOpen(t, client)
	if _, err := openTerminal(client, 80, 24); err == nil {
		t.Error("second session accepted")
	}
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func connects(t *testing.T, addr string) bool {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	_, err = conn.Read(make([]byte, 1))
	return err == nil
}

func TestConnectionRateLimit(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1000, 0)}
	_, addr := start(t, DefaultLimits(), newProbe().screen, func(s *Server) { s.limiter.now = clock.Now })
	for range 20 {
		eventually(t, "connection slot", func() bool { return connects(t, addr) })
	}
	if connects(t, addr) {
		t.Error("21st connection accepted")
	}
	clock.Advance(time.Minute)
	if !connects(t, addr) {
		t.Error("connection refused after the window")
	}
}

func TestIdleConnectionsAreLimited(t *testing.T) {
	limits := DefaultLimits()
	limits.SessionsPerIP = 1
	_, addr := start(t, limits, newProbe().screen)
	first := dial(t, addr)
	dial(t, addr)
	if connects(t, addr) {
		t.Error("third open connection accepted")
	}
	_ = first.Close()
	eventually(t, "connection slot freed", func() bool { return connects(t, addr) })
}

func TestIPv6LimitUsesPrefix(t *testing.T) {
	l := newLimiter(DefaultLimits())
	for range 20 {
		if release, ok := l.connect(netip.MustParseAddr("2001:db8:1:2::1")); ok {
			release()
		} else {
			t.Fatal("refused too early")
		}
	}
	if _, ok := l.connect(netip.MustParseAddr("2001:db8:1:2:ffff::9")); ok {
		t.Error("same /64 accepted")
	}
	if _, ok := l.connect(netip.MustParseAddr("2001:db8:1:3::1")); !ok {
		t.Error("other /64 refused")
	}
}

func TestSilentClientIsDropped(t *testing.T) {
	limits := DefaultLimits()
	limits.HandshakeTimeout = 100 * time.Millisecond
	_, addr := start(t, limits, newProbe().screen)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	if _, err := io.Copy(io.Discard, conn); err != nil {
		t.Errorf("not closed by the server: %v", err)
	}
}
