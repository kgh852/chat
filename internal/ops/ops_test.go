package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func status(h http.Handler, path string) int {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
	return rec.Code
}

func TestReadyz(t *testing.T) {
	var pingErr error
	health := &Health{}
	handler := NewHandler(NewMetrics("test"), health, func(context.Context) error { return pingErr })

	check := func(state string, want int) {
		t.Helper()
		if got := status(handler, "/readyz"); got != want {
			t.Errorf("%s: /readyz = %d, want %d", state, got, want)
		}
		if got := status(handler, "/healthz"); got != http.StatusOK {
			t.Errorf("%s: /healthz = %d", state, got)
		}
	}
	check("normal", http.StatusOK)
	pingErr = errors.New("down")
	check("database down", http.StatusServiceUnavailable)
	pingErr = nil
	health.SetDraining()
	check("draining", http.StatusServiceUnavailable)
}

func TestMetricsExposeVersionAndAppSeries(t *testing.T) {
	m := NewMetrics("1.2.3")
	m.Messages.WithLabelValues("sent").Inc()
	rec := httptest.NewRecorder()
	NewHandler(m, &Health{}, nil).ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	for _, line := range []string{`chat_build_info{version="1.2.3"} 1`, `chat_messages_total{result="sent"} 1`, "process_resident_memory_bytes", "go_goroutines"} {
		if !strings.Contains(rec.Body.String(), line) {
			t.Errorf("missing %s", line)
		}
	}
}

func TestLoggerDropsRemote(t *testing.T) {
	for _, format := range []string{"json", "text"} {
		var out bytes.Buffer
		NewLogger(&out, slog.LevelInfo, format).Error("panic", "remote", "203.0.113.9:1234", "panic", "boom")
		if strings.Contains(out.String(), "203.0.113.9") {
			t.Errorf("address logged: %s", out.String())
		}
		if !strings.Contains(out.String(), "boom") {
			t.Errorf("other attributes lost: %s", out.String())
		}
	}
}

func TestLoggerHidesAddressesInsideErrors(t *testing.T) {
	broken := &net.OpError{
		Op: "write", Net: "tcp",
		Source: &net.TCPAddr{IP: net.ParseIP("10.0.0.5"), Port: 2222},
		Addr:   &net.TCPAddr{IP: net.ParseIP("203.0.113.9"), Port: 50128},
		Err:    errors.New("connection reset by peer"),
	}
	v6 := &net.OpError{Op: "read", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("2001:db8::7"), Port: 50128}, Err: errors.New("reset")}
	for _, format := range []string{"json", "text"} {
		var out bytes.Buffer
		log := NewLogger(&out, slog.LevelInfo, format)
		log.Warn("failed for 203.0.113.9:1", "err", fmt.Errorf("accept: %w", broken), "error", v6, "note", broken.Error(), "peer", broken.Addr)
		log.With("err", broken).WithGroup("ssh").Info("again", slog.Group("conn", "err", v6))
		for _, secret := range []string{"203.0.113.9", "2001:db8::7", "50128"} {
			if strings.Contains(out.String(), secret) {
				t.Errorf("%s: %s in %s", format, secret, out.String())
			}
		}
		if !strings.Contains(out.String(), "connection reset by peer") {
			t.Errorf("%s: the reason is gone: %s", format, out.String())
		}
	}
}

func TestLoggerLimitsRepeatedLines(t *testing.T) {
	var out bytes.Buffer
	log := NewLogger(&out, slog.LevelInfo, "json")
	at := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	write := func(message string) {
		out.Reset()
		record := slog.NewRecord(at, slog.LevelError, message, 0)
		if err := log.With("pod", "a").Handler().Handle(t.Context(), record); err != nil {
			t.Fatal(err)
		}
	}
	written := 0
	for range 100 {
		if write("request failed"); out.Len() > 0 {
			written++
		}
	}
	if written != 5 {
		t.Errorf("%d of 100 lines written", written)
	}
	if write("other"); out.Len() == 0 {
		t.Error("another message was dropped")
	}
	at = at.Add(10 * time.Second)
	if write("request failed"); !strings.Contains(out.String(), `"suppressed":95`) {
		t.Errorf("no count of dropped lines: %s", out.String())
	}
	if write("request failed"); strings.Contains(out.String(), "suppressed") {
		t.Errorf("count repeated: %s", out.String())
	}
}
