package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type Config struct {
	SSHPort            int
	OpsPort            int
	HostKeyPEM         []byte
	DatabaseURL        string
	AdminFingerprints  []string
	MessageRetention   time.Duration
	ShutdownDrainDelay time.Duration
	LogLevel           slog.Level
	LogFormat          string
}

var fingerprintPattern = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

type reader struct {
	getenv   func(string) string
	problems []error
}

func Load(getenv func(string) string) (Config, error) {
	r := &reader{getenv: getenv}
	cfg := Config{
		SSHPort:            read(r, "CHAT_SSH_PORT", "2222", parsePort),
		OpsPort:            read(r, "CHAT_OPS_PORT", "9090", parsePort),
		HostKeyPEM:         read(r, "CHAT_SSH_HOST_KEY", "", decodeHostKey),
		DatabaseURL:        read(r, "CHAT_DATABASE_URL", "", parseDatabaseURL),
		AdminFingerprints:  read(r, "CHAT_ADMIN_FINGERPRINTS", "", parseFingerprints),
		MessageRetention:   read(r, "CHAT_MESSAGE_RETENTION", "720h", parsePositiveDuration),
		ShutdownDrainDelay: read(r, "CHAT_SHUTDOWN_DRAIN_DELAY", "5s", parseDuration),
		LogLevel:           read(r, "CHAT_LOG_LEVEL", "info", parseLevel),
		LogFormat:          read(r, "CHAT_LOG_FORMAT", "json", parseFormat),
	}
	if cfg.SSHPort != 0 && cfg.SSHPort == cfg.OpsPort {
		r.problems = append(r.problems, errors.New("CHAT_SSH_PORT and CHAT_OPS_PORT must differ"))
	}
	if err := errors.Join(r.problems...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func read[T any](r *reader, name, fallback string, parse func(string) (T, error)) T {
	raw := r.getenv(name)
	if raw == "" {
		raw = fallback
	}
	value, err := parse(raw)
	if err != nil {
		r.problems = append(r.problems, fmt.Errorf("%s: %w", name, err))
	}
	return value
}

func parsePort(raw string) (int, error) {
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("must be a port from 1 to 65535")
	}
	return port, nil
}

func parseDatabaseURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("required")
	}
	invalid := errors.New("must be a valid postgres:// URL")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", invalid
	}
	if _, err := pgx.ParseConfig(raw); err != nil {
		return "", invalid
	}
	return raw, nil
}

func parseFingerprints(raw string) ([]string, error) {
	var fingerprints []string
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !fingerprintPattern.MatchString(part) {
			return nil, errors.New("each entry must look like the SHA256:... printed by ssh-keygen -l")
		}
		fingerprints = append(fingerprints, part)
	}
	return fingerprints, nil
}

func parseDuration(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, errors.New("must be a duration such as 5s or 720h")
	}
	return d, nil
}

func parsePositiveDuration(raw string) (time.Duration, error) {
	d, err := parseDuration(raw)
	if err == nil && d == 0 {
		return 0, errors.New("must be longer than zero")
	}
	return d, err
}

func parseLevel(raw string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(raw)); err != nil {
		return 0, errors.New("must be debug, info, warn or error")
	}
	return level, nil
}

func parseFormat(raw string) (string, error) {
	if raw != "json" && raw != "text" {
		return "", errors.New("must be json or text")
	}
	return raw, nil
}
