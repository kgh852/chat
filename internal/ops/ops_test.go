package ops

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
