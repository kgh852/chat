package sshd

import (
	"context"
	"net"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	gossh "golang.org/x/crypto/ssh"

	"github.com/kgh852/chat/internal/ops"
)

func TestHostKeyIsStable(t *testing.T) {
	pem := hostKey(t)
	seen := map[string]bool{}
	for range 2 {
		srv, err := New(pem, DefaultLimits(), newProbe().screen, ops.NewMetrics("test"))
		if err != nil {
			t.Fatal(err)
		}
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = srv.Serve(l) }()
		cfg := clientConfig(gossh.PublicKeys(newSigner(t)))
		cfg.HostKeyCallback = func(_ string, _ net.Addr, key gossh.PublicKey) error {
			seen[gossh.FingerprintSHA256(key)] = true
			return nil
		}
		client, err := gossh.Dial("tcp", l.Addr().String(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		_ = client.Close()
		_ = srv.Stop(context.Background(), "")
	}
	if len(seen) != 1 {
		t.Errorf("saw %d host keys", len(seen))
	}
}

func TestRefuses(t *testing.T) {
	p := newProbe()
	_, addr := start(t, DefaultLimits(), p.screen)
	client := dial(t, addr)
	session := func() *gossh.Session {
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	withPty := session()
	if err := withPty.RequestPty("xterm", 24, 80, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if withPty.Start("id") == nil {
		t.Error("exec accepted")
	}
	if session().RequestSubsystem("sftp") == nil {
		t.Error("sftp accepted")
	}
	if session().Shell() == nil {
		t.Error("shell without a PTY accepted")
	}
	if conn, err := client.Dial("tcp", "127.0.0.1:80"); err == nil {
		_ = conn.Close()
		t.Error("local forwarding accepted")
	}
	if l, err := client.Listen("tcp", "127.0.0.1:0"); err == nil {
		_ = l.Close()
		t.Error("remote forwarding accepted")
	}
	if built := p.built(); len(built) != 0 {
		t.Errorf("built %d screens", len(built))
	}
}

func TestDeadPeerIsDropped(t *testing.T) {
	limits := DefaultLimits()
	limits.KeepaliveEvery, limits.KeepaliveReply = 50*time.Millisecond, 100*time.Millisecond
	_, addr := start(t, limits, func(context.Context, Identity) tea.Model { return ticker{} })

	tcp, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	conn, channels, _, err := gossh.NewClientConn(tcp, addr, clientConfig(gossh.PublicKeys(newSigner(t))))
	if err != nil {
		t.Fatal(err)
	}
	client := gossh.NewClient(conn, channels, make(chan *gossh.Request))
	if _, err := openTerminal(client, 80, 24); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = conn.Wait(); close(done) }()
	closed(t, "dead peer dropped", done)
}

func TestLivePeerIsKept(t *testing.T) {
	limits := DefaultLimits()
	limits.KeepaliveEvery, limits.KeepaliveReply = 20*time.Millisecond, 500*time.Millisecond
	_, addr := start(t, limits, newProbe().screen)
	term := mustOpen(t, dial(t, addr))
	select {
	case <-term.done:
		t.Error("answering client dropped")
	case <-time.After(300 * time.Millisecond):
	}
}

type ticker struct{ n int }

func tick() tea.Msg { time.Sleep(5 * time.Millisecond); return struct{}{} }

func (m ticker) Init() tea.Cmd { return tick }

func (m ticker) Update(tea.Msg) (tea.Model, tea.Cmd) { return ticker{m.n + 1}, tick }

func (m ticker) View() tea.View { return tea.NewView(time.Now().String()) }

func TestTerminalSizeIsClamped(t *testing.T) {
	p := newProbe()
	_, addr := start(t, DefaultLimits(), p.screen)
	const huge = 4294967295
	term, err := openTerminal(dial(t, addr), huge, huge)
	if err != nil {
		t.Fatal(err)
	}
	next := func(what string, width, height int) {
		t.Helper()
		deadline := time.After(wait)
		for {
			select {
			case size := <-p.sizes:
				if size.Width > 300 || size.Height > 100 {
					t.Fatalf("%s: %+v", what, size)
				}
				if size.Width == width && size.Height == height {
					return
				}
			case <-deadline:
				t.Fatalf("%s: no %dx%d", what, width, height)
			}
		}
	}
	next("first size", 300, 100)
	if err := term.WindowChange(24, 80); err != nil {
		t.Fatal(err)
	}
	next("normal change", 80, 24)
	if err := term.WindowChange(huge, huge); err != nil {
		t.Fatal(err)
	}
	next("huge change", 300, 100)
}

func TestScreenPanicEndsOneSession(t *testing.T) {
	_, addr := start(t, DefaultLimits(), newProbe().screen)
	broken, healthy := mustOpen(t, dial(t, addr)), mustOpen(t, dial(t, addr))
	_, _ = broken.in.Write([]byte("p"))
	closed(t, "broken session ended", broken.done)
	select {
	case <-healthy.done:
		t.Fatal("healthy session ended")
	default:
	}
	_, _ = healthy.in.Write([]byte("q"))
	closed(t, "healthy session still answers", healthy.done)
}

func TestStopShowsNotice(t *testing.T) {
	srv, addr := start(t, DefaultLimits(), newProbe().screen)
	first, second := mustOpen(t, dial(t, addr)), mustOpen(t, dial(t, addr))
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := srv.Stop(ctx, "Back soon."); err != nil {
		t.Errorf("stop: %v", err)
	}
	for _, term := range []*terminal{first, second} {
		closed(t, "session ended", term.done)
		if !term.out.contains("Back soon.") {
			t.Error("no notice")
		}
	}
}

func TestUnknownTerminalSizeStillDraws(t *testing.T) {
	_, addr := start(t, DefaultLimits(), newProbe().screen)
	term, err := openTerminal(dial(t, addr), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "screen drawn", func() bool { return term.out.contains("ready") })
}
