package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"
	gossh "golang.org/x/crypto/ssh"

	"github.com/kgh852/chat/internal/config"
	"github.com/kgh852/chat/internal/sshd"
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

func startPod(t *testing.T, databaseURL string, admins ...string) (addr string, stop func() error) {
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
		"CHAT_ADMIN_FINGERPRINTS":   strings.Join(admins, ","),
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		result <- run(ctx, nil, func(name string) string { return env[name] }, io.Discard, sshd.DefaultLimits())
	}()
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

func newKey(t *testing.T) gossh.Signer {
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

func connect(t *testing.T, addr, login string) *person {
	t.Helper()
	return connectWith(t, addr, login, newKey(t))
}

func connectWith(t *testing.T, addr, login string, signer gossh.Signer) *person {
	t.Helper()
	var err error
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

func (p *person) registers(name string) {
	p.t.Helper()
	p.sees("Pick a nickname: "+name, 5*time.Second)
	p.types("\r")
	p.sees("make a room", 5*time.Second)
}

var codePattern = regexp.MustCompile(`Invite code: (\w{4}-\w{4}-\w{2})`)

func (p *person) makesRoom(name string) (code string) {
	p.t.Helper()
	p.types("n")
	p.sees("Room name:", 2*time.Second)
	p.types(name + "\r")
	p.sees("# "+name, 2*time.Second)
	p.sees("Invite code: ", 2*time.Second)
	return codePattern.FindStringSubmatch(p.screen.String())[1]
}

func (p *person) joinsRoom(name, code string) {
	p.t.Helper()
	p.types("j")
	p.sees("Invite code:", 2*time.Second)
	p.types(code + "\r")
	p.sees("# "+name, 2*time.Second)
}

func (p *person) loses(text string, within time.Duration) {
	p.t.Helper()
	deadline := time.Now().Add(within)
	for strings.Contains(p.screen.String(), text) {
		if time.Now().After(deadline) {
			p.t.Fatalf("still shows %q:\n%s", text, p.screen.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTwoPeopleTalk(t *testing.T) {
	db := storetest.New(t)
	first, stopFirst := startPod(t, db.URL)
	second, _ := startPod(t, db.URL)
	mina, jun, stranger := connect(t, first, "mina"), connect(t, second, "jun"), connect(t, second, "stranger")
	mina.registers("mina")
	jun.registers("jun")
	stranger.registers("stranger")
	code := mina.makesRoom("우리 방")
	jun.joinsRoom("우리 방", code)

	mina.types("안녕\r")
	jun.sees("mina 안녕", 2*time.Second)
	jun.types("반가워\r")
	mina.sees("jun 반가워", 2*time.Second)
	if strings.Contains(stranger.screen.String(), "우리 방") {
		t.Errorf("a stranger sees the room:\n%s", stranger.screen.String())
	}

	if err := stopFirst(); err != nil {
		t.Errorf("stop: %v", err)
	}
	<-mina.ended
	mina.sees(restartNotice, time.Second)
	jun.types("still here\r")
	jun.sees("jun still here", 2*time.Second)
}

func TestDirectChatAcrossPods(t *testing.T) {
	db := storetest.New(t)
	first, _ := startPod(t, db.URL)
	second, _ := startPod(t, db.URL)
	mina, jun := connect(t, first, "mina"), connect(t, second, "jun")
	mina.registers("mina")
	jun.registers("jun")
	jun.joinsRoom("dev", mina.makesRoom("dev"))

	mina.types("/dm jun\r")
	mina.sees("@ jun", 2*time.Second)
	mina.types("비밀이야\r")
	mina.sees("mina 비밀이야", 2*time.Second)
	jun.sees("  mina        1", 2*time.Second)
	jun.types("\t")
	jun.sees("@ mina", 2*time.Second)
	jun.sees("mina 비밀이야", 2*time.Second)
}

func TestKickedPersonIsOutAtOnce(t *testing.T) {
	db := storetest.New(t)
	first, _ := startPod(t, db.URL)
	second, _ := startPod(t, db.URL)
	mina, jun := connect(t, first, "mina"), connect(t, second, "jun")
	mina.registers("mina")
	jun.registers("jun")
	code := mina.makesRoom("dev")
	jun.joinsRoom("dev", code)
	mina.types("/kick jun\r")
	mina.sees("Removed. New invite code:", 2*time.Second)
	jun.sees("You are no longer in that room.", 2*time.Second)
	jun.types("j")
	jun.sees("Invite code:", 2*time.Second)
	jun.types(code + "\r")
	jun.sees("No room has that code.", 2*time.Second)
}

func TestBanEndsSessionsEverywhere(t *testing.T) {
	db := storetest.New(t)
	boss, bad := newKey(t), newKey(t)
	admin := gossh.FingerprintSHA256(boss.PublicKey())
	first, _ := startPod(t, db.URL, admin)
	second, _ := startPod(t, db.URL, admin)
	chief := connectWith(t, first, "boss", boss)
	chief.registers("boss")
	here := connectWith(t, first, "jun", bad)
	here.registers("jun")
	there := connectWith(t, second, "jun", bad)
	there.sees("make a room", 5*time.Second)
	here.joinsRoom("dev", chief.makesRoom("dev"))
	here.types("spam\r")
	chief.sees("jun spam", 2*time.Second)

	chief.types("/delete jun\r")
	chief.sees("Done.", 2*time.Second)
	chief.loses("jun spam", 2*time.Second)
	chief.types("/ban jun\r")
	here.sees("This key is banned.", 2*time.Second)
	there.sees("This key is banned.", 2*time.Second)
	connectWith(t, second, "jun", bad).sees("This key is banned.", 5*time.Second)
}
