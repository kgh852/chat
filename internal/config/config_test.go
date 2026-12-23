package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"log/slog"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func validEnv(t *testing.T) map[string]string {
	t.Helper()
	key, err := NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"CHAT_SSH_HOST_KEY": key,
		"CHAT_DATABASE_URL": "postgres://chat:chat@localhost:5432/chat",
	}
}

func load(env map[string]string) (Config, error) {
	return Load(func(name string) string { return env[name] })
}

func TestLoadReportsEveryProblem(t *testing.T) {
	_, err := load(nil)
	if err == nil {
		t.Fatal("empty env accepted")
	}
	for _, name := range []string{"CHAT_SSH_HOST_KEY", "CHAT_DATABASE_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(validEnv(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSHPort != 2222 || cfg.OpsPort != 9090 {
		t.Errorf("ports = %d, %d", cfg.SSHPort, cfg.OpsPort)
	}
	if cfg.MessageRetention != 720*time.Hour || cfg.ShutdownDrainDelay != 5*time.Second {
		t.Errorf("retention %v, drain %v", cfg.MessageRetention, cfg.ShutdownDrainDelay)
	}
	if cfg.LogLevel != slog.LevelInfo || cfg.LogFormat != "json" {
		t.Errorf("log %v %q", cfg.LogLevel, cfg.LogFormat)
	}
	if len(cfg.AdminFingerprints) != 0 {
		t.Errorf("admins = %v", cfg.AdminFingerprints)
	}
}

func TestLoadReadsValues(t *testing.T) {
	env := validEnv(t)
	first := "SHA256:" + strings.Repeat("a", 43)
	second := "SHA256:" + strings.Repeat("b", 43)
	env["CHAT_SSH_PORT"] = "2022"
	env["CHAT_ADMIN_FINGERPRINTS"] = first + ", " + second
	env["CHAT_MESSAGE_RETENTION"] = "24h"
	env["CHAT_SHUTDOWN_DRAIN_DELAY"] = "0s"
	env["CHAT_LOG_LEVEL"] = "debug"
	env["CHAT_LOG_FORMAT"] = "text"
	cfg, err := load(env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSHPort != 2022 || cfg.MessageRetention != 24*time.Hour || cfg.ShutdownDrainDelay != 0 {
		t.Errorf("cfg = %+v", cfg)
	}
	if !slices.Equal(cfg.AdminFingerprints, []string{first, second}) {
		t.Errorf("admins = %v", cfg.AdminFingerprints)
	}
	if cfg.LogLevel != slog.LevelDebug || cfg.LogFormat != "text" {
		t.Errorf("log %v %q", cfg.LogLevel, cfg.LogFormat)
	}
}

func ecdsaKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := gossh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(block))
}

func TestLoadRejects(t *testing.T) {
	cases := []struct{ name, variable, value string }{
		{"port zero", "CHAT_SSH_PORT", "0"},
		{"port too high", "CHAT_SSH_PORT", "65536"},
		{"port not a number", "CHAT_SSH_PORT", "abc"},
		{"same ports", "CHAT_SSH_PORT", "9090"},
		{"key not base64", "CHAT_SSH_HOST_KEY", "%%%"},
		{"key not a key", "CHAT_SSH_HOST_KEY", "aGVsbG8="},
		{"key not ed25519", "CHAT_SSH_HOST_KEY", ecdsaKey(t)},
		{"fingerprint prefix", "CHAT_ADMIN_FINGERPRINTS", strings.Repeat("a", 43)},
		{"fingerprint length", "CHAT_ADMIN_FINGERPRINTS", "SHA256:abc"},
		{"retention", "CHAT_MESSAGE_RETENTION", "0s"},
		{"drain", "CHAT_SHUTDOWN_DRAIN_DELAY", "-1s"},
		{"level", "CHAT_LOG_LEVEL", "loud"},
		{"format", "CHAT_LOG_FORMAT", "xml"},
		{"database scheme", "CHAT_DATABASE_URL", "mysql://localhost/chat"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := validEnv(t)
			env[c.variable] = c.value
			_, err := load(env)
			if err == nil || !strings.Contains(err.Error(), c.variable) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestErrorsDoNotContainSecrets(t *testing.T) {
	for _, url := range []string{"postgres://chat:hunter2@local host/chat", "postgres://chat:hunter2@localhost:notaport/chat"} {
		env := validEnv(t)
		env["CHAT_DATABASE_URL"] = url
		_, err := load(env)
		if err == nil {
			t.Fatalf("%s accepted", url)
		}
		if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("password in error: %v", err)
		}
	}
}

func TestEnvExampleAndDocsMatchConfig(t *testing.T) {
	asked := map[string]bool{}
	_, _ = Load(func(name string) string { asked[name] = true; return "" })
	want := slices.Sorted(maps.Keys(asked))
	for _, path := range []string{"../../.env.example", "../../docs/config.md"} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, name := range regexp.MustCompile(`CHAT_[A-Z_]+`).FindAllString(string(content), -1) {
			found[name] = true
		}
		if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, want) {
			t.Errorf("%s lists %v, config reads %v", path, got, want)
		}
	}
}
