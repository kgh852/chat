package sshd

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	gossh "golang.org/x/crypto/ssh"
)

func roomyLimits() Limits {
	limits := DefaultLimits()
	limits.ConnectionsPerIPPerMinute = 1000
	return limits
}

func TestOnlyKnownEnvironmentIsKept(t *testing.T) {
	_, addr := start(t, DefaultLimits(), newProbe().screen)
	session, err := dial(t, addr).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if session.Setenv("LD_PRELOAD", "x") == nil {
		t.Error("unknown name accepted")
	}
	if session.Setenv("COLORTERM", strings.Repeat("x", 5000)) == nil {
		t.Error("huge value accepted")
	}
	accepted := 0
	for range 100 {
		if session.Setenv("COLORTERM", "truecolor") == nil {
			accepted++
		}
	}
	if accepted == 0 || accepted > 8 {
		t.Errorf("accepted %d variables", accepted)
	}
}

func TestUnendingInputEndsTheSession(t *testing.T) {
	for name, opening := range map[string]string{"paste": "\x1b[200~", "control string": "\x1b]0;"} {
		t.Run(name, func(t *testing.T) {
			_, addr := start(t, DefaultLimits(), newProbe().screen)
			term := mustOpen(t, dial(t, addr))
			go func() {
				_, _ = term.in.Write([]byte(opening))
				chunk := []byte(strings.Repeat("a", 32<<10))
				for {
					if _, err := term.in.Write(chunk); err != nil {
						return
					}
				}
			}()
			closed(t, "session ended", term.done)
		})
	}
}

type pasteModel struct {
	probeModel
	pasted chan string
}

func (m pasteModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if paste, ok := msg.(tea.PasteMsg); ok {
		m.pasted <- paste.Content
	}
	return m, nil
}

func TestOrdinaryPasteArrivesWhole(t *testing.T) {
	pasted := make(chan string, 1)
	_, addr := start(t, DefaultLimits(), func(context.Context, Identity) tea.Model {
		return pasteModel{probeModel{newProbe()}, pasted}
	})
	term := mustOpen(t, dial(t, addr))
	if !term.out.contains("\x1b[?2004h") {
		t.Error("bracketed paste is off")
	}
	want := strings.Repeat("안녕 ", 3000)
	_, _ = term.in.Write([]byte("\x1b[200~" + want + "\x1b[201~"))
	select {
	case got := <-pasted:
		if got != want {
			t.Errorf("got %d bytes, want %d", len(got), len(want))
		}
	case <-time.After(wait):
		t.Fatal("no paste")
	}
}

func settledGoroutines(t *testing.T, most int) {
	t.Helper()
	eventually(t, "goroutines ended", func() bool { return runtime.NumGoroutine() <= most })
}

func TestInputAfterQuitLeavesNothingRunning(t *testing.T) {
	_, addr := start(t, roomyLimits(), newProbe().screen)
	client := dial(t, addr)
	closed(t, "first session", quitWhileTyping(t, client))
	before := runtime.NumGoroutine()
	for range 20 {
		closed(t, "session ended", quitWhileTyping(t, client))
	}
	settledGoroutines(t, before+5)
}

func quitWhileTyping(t *testing.T, client *gossh.Client) <-chan struct{} {
	t.Helper()
	term := mustOpen(t, client)
	_, _ = term.in.Write([]byte("q" + strings.Repeat("x", 2000)))
	return term.done
}

func TestClosingTheChannelStopsTheScreen(t *testing.T) {
	ended := make(chan struct{}, 20)
	p := newProbe()
	srv, addr := start(t, roomyLimits(), func(ctx context.Context, id Identity) tea.Model {
		context.AfterFunc(ctx, func() { ended <- struct{}{} })
		return p.screen(ctx, id)
	})
	client := dial(t, addr)
	mustOpen(t, client)
	before := runtime.NumGoroutine()
	for range 10 {
		_ = mustOpen(t, client).Close()
		select {
		case <-ended:
		case <-time.After(wait):
			t.Fatal("screen still running after its channel closed")
		}
	}
	settledGoroutines(t, before+5)
	eventually(t, "slots freed", func() bool { return srv.limiter.openSessions() == 1 })
}

func TestSlotIsHeldUntilTheScreenEnds(t *testing.T) {
	leave := make(chan struct{})
	srv, addr := start(t, roomyLimits(), func(context.Context, Identity) tea.Model {
		return stubborn{leave: leave}
	})
	term := mustOpen(t, dial(t, addr))
	_, _ = term.in.Write([]byte("x"))
	time.Sleep(50 * time.Millisecond)
	_ = term.Close()
	time.Sleep(100 * time.Millisecond)
	if open := srv.limiter.openSessions(); open != 1 {
		t.Errorf("%d slots held while the screen runs", open)
	}
	close(leave)
	eventually(t, "slot freed", func() bool { return srv.limiter.openSessions() == 0 })
}

type stubborn struct{ leave chan struct{} }

func (m stubborn) Init() tea.Cmd { return nil }

func (m stubborn) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		<-m.leave
	}
	return m, nil
}

func (m stubborn) View() tea.View { return tea.NewView("ready") }

func TestRefusedOpensEndTheConnection(t *testing.T) {
	limits := DefaultLimits()
	limits.SessionsPerIP = 1
	_, addr := start(t, limits, newProbe().screen)
	client := dial(t, addr)
	mustOpen(t, client)
	refused := 0
	for ; refused < 200; refused++ {
		_, _, err := client.OpenChannel("session", nil)
		var open *gossh.OpenChannelError
		if !errors.As(err, &open) {
			break
		}
	}
	if refused == 200 {
		t.Error("connection kept after 200 refused sessions")
	}
}

func TestSessionOpensAreRateLimited(t *testing.T) {
	limits := DefaultLimits()
	limits.ConnectionsPerIPPerMinute = 3
	_, addr := start(t, limits, newProbe().screen)
	client := dial(t, addr)
	for range 3 {
		term := mustOpen(t, client)
		_, _ = term.in.Write([]byte("q"))
		closed(t, "session ended", term.done)
	}
	if _, err := openTerminal(client, 80, 24); err == nil {
		t.Error("fourth session in a minute accepted")
	}
}

func impatient() Limits {
	limits := DefaultLimits()
	limits.HandshakeTimeout, limits.UnusedTimeout = 200*time.Millisecond, 200*time.Millisecond
	return limits
}

func ends(client *gossh.Client) <-chan struct{} {
	done := make(chan struct{})
	go func() { _ = client.Wait(); close(done) }()
	return done
}

func TestUnusedConnectionIsDropped(t *testing.T) {
	_, addr := start(t, impatient(), newProbe().screen)
	never := dial(t, addr)
	closed(t, "connection without a session dropped", ends(never))

	after := dial(t, addr)
	term := mustOpen(t, after)
	_, _ = term.in.Write([]byte("q"))
	closed(t, "connection dropped after its last session", ends(after))
}

func TestSessionWithoutShellIsDropped(t *testing.T) {
	_, addr := start(t, impatient(), newProbe().screen)
	client := dial(t, addr)
	if _, err := client.NewSession(); err != nil {
		t.Fatal(err)
	}
	closed(t, "session without a shell dropped", ends(client))
}

func TestUsedConnectionIsKept(t *testing.T) {
	_, addr := start(t, impatient(), newProbe().screen)
	term := mustOpen(t, dial(t, addr))
	select {
	case <-term.done:
		t.Error("open session dropped")
	case <-time.After(700 * time.Millisecond):
	}
}

func TestSlowPeopleCanFinishTheHandshake(t *testing.T) {
	if got := DefaultLimits().HandshakeTimeout; got < 30*time.Second {
		t.Errorf("%s to answer the host key question", got)
	}
}

func TestSideDataIsDiscarded(t *testing.T) {
	_, addr := start(t, DefaultLimits(), newProbe().screen)
	channel, requests, err := dial(t, addr).OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go gossh.DiscardRequests(requests)
	written := make(chan struct{})
	go func() {
		if _, err := channel.Stderr().Write(make([]byte, 5<<20)); err == nil {
			close(written)
		}
	}()
	closed(t, "unused data read and dropped", written)
}

type slowModel struct{ probeModel }

func (m slowModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		time.Sleep(20 * time.Millisecond)
	}
	return m, nil
}

func TestKeysFasterThanTheScreenEndTheSession(t *testing.T) {
	_, addr := start(t, DefaultLimits(), func(context.Context, Identity) tea.Model {
		return slowModel{probeModel{newProbe()}}
	})
	term := mustOpen(t, dial(t, addr))
	go func() { _, _ = term.in.Write([]byte(strings.Repeat("a", 1<<20))) }()
	closed(t, "flooding session ended", term.done)
}
