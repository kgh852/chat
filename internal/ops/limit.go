package ops

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const (
	linesPerMessage = 5
	lineWindow      = 10 * time.Second
	mostMessages    = 1000
)

type lineCount struct {
	start      time.Time
	written    int
	suppressed int
}

type lineLimit struct {
	mu     sync.Mutex
	counts map[string]*lineCount
}

func (l *lineLimit) take(message string, now time.Time) (suppressed int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := l.counts[message]
	if count == nil {
		if len(l.counts) >= mostMessages {
			clear(l.counts)
		}
		count = &lineCount{start: now}
		l.counts[message] = count
	}
	if now.Sub(count.start) >= lineWindow {
		suppressed = count.suppressed
		*count = lineCount{start: now}
	}
	if count.written == linesPerMessage {
		count.suppressed++
		return 0, false
	}
	count.written++
	return suppressed, true
}

type limitedHandler struct {
	slog.Handler
	limit *lineLimit
}

func (h limitedHandler) Handle(ctx context.Context, record slog.Record) error {
	suppressed, ok := h.limit.take(record.Message, record.Time)
	if !ok {
		return nil
	}
	if suppressed > 0 {
		record = record.Clone()
		record.AddAttrs(slog.Int("suppressed", suppressed))
	}
	return h.Handler.Handle(ctx, record)
}

func (h limitedHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return limitedHandler{h.Handler.WithAttrs(attrs), h.limit}
}

func (h limitedHandler) WithGroup(name string) slog.Handler {
	return limitedHandler{h.Handler.WithGroup(name), h.limit}
}
