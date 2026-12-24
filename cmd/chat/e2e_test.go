package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"
	gossh "golang.org/x/crypto/ssh"

	"github.com/kgh852/chat/internal/config"
	"github.com/kgh852/chat/internal/store/storetest"
)

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

func startPod(t *testing.T, databaseURL string) (addr string, stop func() error) {
	t.Helper()
	key, err := config.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"CHAT_SSH_HOST_KEY":         key,
		"CHAT_DATABASE_URL":         databaseURL,
		"CHAT_SSH_PORT":             freePort(t),
		"CHAT_OPS_PORT":             freePort(t),
		"CHAT_SHUTDOWN_DRAIN_DELAY": "0s",
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- run(ctx, nil, func(name string) string { return env[name] }, io.Discard) }()
	stop = func() error {
		cancel()
		select {
		case err := <-result:
			result <- err
			return err
		case <-time.After(15 * time.Second):
			return fmt.Errorf("pod did not stop")
		}
	}
	t.Cleanup(func() { _ = stop() })
	return "127.0.0.1:" + env["CHAT_SSH_PORT"], stop
}

type display struct {
	mu       sync.Mutex
	emulator *cvt.Emulator
}

func newDisplay(columns, rows int) *display {
	d := &display{emulator: cvt.NewEmulator(columns, rows)}
	go func() { _, _ = io.Copy(io.Discard, d.emulator) }()
	return d
}

func (d *display) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.emulator.Write(p)
}

func (d *display) String() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.emulator.String()
}

type person struct {
	t      *testing.T
	screen *display
	in     io.Writer
	ended  chan struct{}
}

func connect(t *testing.T, addr, login string) *person {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &gossh.ClientConfig{
		User: login, Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)}, HostKeyCallback: gossh.InsecureIgnoreHostKey(),
	}
	var client *gossh.Client
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if client, err = gossh.Dial("tcp", addr, cfg); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = client.Close() })
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	p := &person{t: t, screen: newDisplay(100, 24), ended: make(chan struct{})}
	session.Stdout = p.screen
	if p.in, err = session.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := session.RequestPty("xterm-256color", 24, 100, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = session.Wait(); close(p.ended) }()
	return p
}

func (p *person) sees(text string, within time.Duration) {
	p.t.Helper()
	deadline := time.Now().Add(within)
	for !strings.Contains(p.screen.String(), text) {
		if time.Now().After(deadline) {
			p.t.Fatalf("never saw %q:\n%s", text, p.screen.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *person) types(text string) {
	p.t.Helper()
	if _, err := io.WriteString(p.in, text); err != nil {
		p.t.Fatal(err)
	}
}

func (p *person) joins(name string) {
	p.t.Helper()
	p.sees("Pick a nickname: "+name, 5*time.Second)
	p.types("\r")
	p.sees("# lobby", 5*time.Second)
}

func TestTwoPeopleTalk(t *testing.T) {
	db := storetest.New(t)
	first, stopFirst := startPod(t, db.URL)
	second, _ := startPod(t, db.URL)
	mina, jun := connect(t, first, "mina"), connect(t, second, "jun")
	mina.joins("mina")
	jun.joins("jun")

	mina.types("안녕\r")
	jun.sees("mina 안녕", 2*time.Second)
	jun.types("반가워\r")
	mina.sees("jun 반가워", 2*time.Second)

	if err := stopFirst(); err != nil {
		t.Errorf("stop: %v", err)
	}
	<-mina.ended
	mina.sees(restartNotice, time.Second)
	jun.types("still here\r")
	jun.sees("jun still here", 2*time.Second)
}
