package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"github.com/kgh852/chat/internal/config"
	"github.com/kgh852/chat/internal/sshd"
	"github.com/kgh852/chat/internal/store/storetest"
)

const (
	loadSessions  = 70
	loadObservers = 20
	loadPerSecond = 10
	loadDuration  = 40 * time.Second
	loadPrefix    = "load"
)

func TestMain(m *testing.M) {
	if os.Getenv("CHAT_LOAD_SERVER") == "" {
		os.Exit(m.Run())
	}
	go func() { _ = http.ListenAndServe("127.0.0.1:6060", nil) }()
	limits := sshd.DefaultLimits()
	limits.SessionsPerIP, limits.ConnectionsPerIPPerMinute = 10*loadSessions, 10*loadSessions
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, nil, os.Getenv, os.Stderr, limits); err != nil {
		panic(err)
	}
}

type observer struct {
	mu     sync.Mutex
	screen *display
	seen   map[string]time.Time
}

var token = regexp.MustCompile(loadPrefix + `\d{4}`)

func (o *observer) Write(p []byte) (int, error) {
	n, err := o.screen.Write(p)
	now := time.Now()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, found := range token.FindAllString(o.screen.String(), -1) {
		if _, known := o.seen[found]; !known {
			o.seen[found] = now
		}
	}
	return n, err
}

func (o *observer) at(name string) (time.Time, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	when, ok := o.seen[name]
	return when, ok
}

func openLoadSession(t *testing.T, addr string, signer gossh.Signer, columns, rows int, out io.Writer) io.Writer {
	t.Helper()
	client, err := gossh.Dial("tcp", addr, &gossh.ClientConfig{
		User: "load", Auth: []gossh.AuthMethod{gossh.PublicKeys(signer)}, HostKeyCallback: gossh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	session.Stdout = out
	in, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.RequestPty("xterm-256color", rows, columns, gossh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	return in
}

func residentMiB(metricsURL string) float64 {
	resp, err := http.Get(metricsURL)
	if err != nil {
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	found := regexp.MustCompile(`(?m)^process_resident_memory_bytes (\S+)`).FindSubmatch(body)
	if found == nil {
		return 0
	}
	bytes, _ := strconv.ParseFloat(string(found[1]), 64)
	return bytes / (1 << 20)
}

func saveProfile(t *testing.T, path, name string) {
	dir := os.Getenv("CHAT_LOAD_PROFILES")
	if dir == "" {
		return
	}
	resp, err := http.Get("http://127.0.0.1:6060/debug/pprof/" + path)
	if err != nil {
		t.Error(err)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if err := os.WriteFile(filepath.Join(dir, name+".pprof"), body, 0o600); err != nil {
		t.Error(err)
	}
}

func TestLoad(t *testing.T) {
	columns, rows, memoryLimit := 120, 40, 256.0
	switch os.Getenv("CHAT_LOAD") {
	case "normal":
	case "largest":
		columns, rows, memoryLimit = 200, 60, 512.0
	default:
		t.Skip("CHAT_LOAD is not normal or largest")
	}
	db := storetest.New(t)
	st := db.Open(t)
	db.Lobby(t)
	key, err := config.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	sshPort, opsPort := freePort(t), freePort(t)
	server := exec.CommandContext(t.Context(), os.Args[0])
	server.Env = append(os.Environ(), "CHAT_LOAD_SERVER=1", "CHAT_SSH_HOST_KEY="+key, "CHAT_DATABASE_URL="+db.URL,
		"CHAT_SSH_PORT="+sshPort, "CHAT_OPS_PORT="+opsPort)
	server.Stderr = os.Stderr
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	metricsURL := "http://127.0.0.1:" + opsPort + "/metrics"
	for deadline := time.Now().Add(20 * time.Second); residentMiB(metricsURL) == 0; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("server never started")
		}
	}
	idle := residentMiB(metricsURL)

	var observers []*observer
	var inputs []io.Writer
	for i := range loadSessions {
		signer := newKey(t)
		user, err := st.CreateUser(t.Context(), gossh.FingerprintSHA256(signer.PublicKey()), fmt.Sprintf("user%03d", i))
		if err != nil {
			t.Fatal(err)
		}
		db.Join(t, storetest.LobbyID, user.ID)
		out := io.Discard
		if i < loadObservers {
			o := &observer{screen: newDisplay(columns, rows), seen: map[string]time.Time{}}
			observers, out = append(observers, o), o
		}
		inputs = append(inputs, openLoadSession(t, "127.0.0.1:"+sshPort, signer, columns, rows, out))
	}
	time.Sleep(time.Second)
	for _, in := range inputs {
		if _, err := io.WriteString(in, "\r"); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(2 * time.Second)
	settled, peak := residentMiB(metricsURL), 0.0

	profiled := make(chan struct{})
	go func() { defer close(profiled); saveProfile(t, "profile?seconds=15", "cpu") }()
	defer func() { <-profiled }()

	sent := map[string]time.Time{}
	senders := inputs[loadObservers : loadObservers+2*loadPerSecond]
	ticker := time.NewTicker(time.Second / loadPerSecond)
	defer ticker.Stop()
	for i := range int(loadDuration.Seconds()) * loadPerSecond {
		<-ticker.C
		name := fmt.Sprintf("%s%04d", loadPrefix, i)
		sent[name] = time.Now()
		if _, err := io.WriteString(senders[i%len(senders)], name+"\r"); err != nil {
			t.Fatal(err)
		}
		if i%loadPerSecond == 0 {
			peak = max(peak, residentMiB(metricsURL))
		}
	}
	saveProfile(t, "heap?gc=1", "heap")
	time.Sleep(3 * time.Second)

	var delays []time.Duration
	lost := 0
	for name, at := range sent {
		for _, o := range observers {
			if when, ok := o.at(name); ok {
				delays = append(delays, when.Sub(at))
			} else {
				lost++
			}
		}
	}
	slices.Sort(delays)
	if len(delays) == 0 {
		t.Fatal("nothing delivered")
	}
	p50, p99 := delays[len(delays)/2], delays[len(delays)*99/100]
	t.Logf("terminal=%dx%d sessions=%d messages=%d observed=%d lost=%d p50=%v p99=%v max=%v rss_idle=%.0fMiB rss_connected=%.0fMiB rss_peak=%.0fMiB",
		columns, rows, loadSessions, len(sent), len(delays), lost, p50, p99, delays[len(delays)-1], idle, settled, peak)
	if lost > 0 || p99 >= 500*time.Millisecond || peak >= memoryLimit {
		t.Error("criteria missed")
	}
}
