package ops

import (
	"io"
	"log/slog"
)

func NewLogger(w io.Writer, level slog.Level, format string) *slog.Logger {
	options := &slog.HandlerOptions{Level: level, ReplaceAttr: dropClientAddress}
	if format == "text" {
		return slog.New(slog.NewTextHandler(w, options))
	}
	return slog.New(slog.NewJSONHandler(w, options))
}

func dropClientAddress(_ []string, attr slog.Attr) slog.Attr {
	if attr.Key == "remote" {
		return slog.Attr{}
	}
	return attr
}
