package sshd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	gossh "golang.org/x/crypto/ssh"

	"github.com/kgh852/chat/internal/config"
	"github.com/kgh852/chat/internal/ops"
)

const wait = 5 * time.Second

type probe struct {
	mu         sync.Mutex
	identities []Identity
	sizes      chan tea.WindowSizeMsg
}

func newProbe() *probe {
	return &probe{sizes: make(chan tea.WindowSizeMsg, 100)}
}

func (p *probe) screen(_ context.Context, id Identity) tea.Model {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.identities = append(p.identities, id)
	return probeModel{p}
}

func (p *probe) built() []Identity {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Identity(nil), p.identities...)
}

type probeModel struct{ probe *probe }

func (m probeModel) Init() tea.Cmd { return nil }

func (m probeModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.probe.sizes <- msg
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q":
			return m, tea.Quit
		case "p":
			panic("boom")
		}
	}
	return m, nil
}

func (m probeModel) View() tea.View { return tea.NewView("ready") }

func hostKey(t *testing.T) []byte {
	t.Helper()
	encoded, err := config.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	pem, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return pem
}

func start(t *testing.T, limits Limits, screen Screen, setup ...func(*Server)) (*Server, string) {
	t.Helper()
	srv, err := New(hostKey(t), limits, screen, ops.NewMetrics("test"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range setup {
		f(srv)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = srv.Stop(ctx, "")
	})
	return srv, l.Addr().String()
}

func newSigner(t *testing.T) gossh.Signer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func clientConfig(auth ...gossh.AuthMethod) *gossh.ClientConfig {
	return &gossh.ClientConfig{User: "mina", Auth: auth, HostKeyCallback: gossh.InsecureIgnoreHostKey(), Timeout: wait}
}

func noPrompts(_, _ string, questions []string, _ []bool) ([]string, error) {
	return make([]string, len(questions)), nil
}

func dial(t *testing.T, addr string, auth ...gossh.AuthMethod) *gossh.Client {
	t.Helper()
	if len(auth) == 0 {
		auth = []gossh.AuthMethod{gossh.PublicKeys(newSigner(t))}
	}
	client, err := gossh.Dial("tcp", addr, clientConfig(auth...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) contains(s string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.Contains(o.buf.String(), s)
}

type terminal struct {
	*gossh.Session
	out  *output
	in   interface{ Write([]byte) (int, error) }
	done chan struct{}
}

func openTerminal(client *gossh.Client, columns, rows int) (*terminal, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	out := &output{}
	session.Stdout = out
	in, err := session.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := session.RequestPty("xterm-256color", rows, columns, gossh.TerminalModes{}); err != nil {
		return nil, err
	}
	if err := session.Shell(); err != nil {
		return nil, err
	}
	term := &terminal{Session: session, out: out, in: in, done: make(chan struct{})}
	go func() { _ = session.Wait(); close(term.done) }()
	return term, nil
}

func mustOpen(t *testing.T, client *gossh.Client) *terminal {
	t.Helper()
	term, err := openTerminal(client, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "screen drawn", func() bool { return term.out.contains("ready") })
	return term
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func closed(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatalf("timed out: %s", what)
	}
}

func (o *output) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}
