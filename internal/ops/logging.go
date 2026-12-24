package ops

import (
	"io"
	"log/slog"
	"net"
	"regexp"
)

const hiddenAddress = "<address>"

var addressPattern = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b|\[[0-9a-fA-F:.]*:[0-9a-fA-F:.]*(?:%\w+)?\](?::\d+)?`)

func NewLogger(w io.Writer, level slog.Level, format string) *slog.Logger {
	options := &slog.HandlerOptions{Level: level, ReplaceAttr: dropClientAddress}
	var handler slog.Handler = slog.NewJSONHandler(w, options)
	if format == "text" {
		handler = slog.NewTextHandler(w, options)
	}
	return slog.New(limitedHandler{handler, &lineLimit{counts: map[string]*lineCount{}}})
}

func dropClientAddress(_ []string, attr slog.Attr) slog.Attr {
	if attr.Key == "remote" {
		return slog.Attr{}
	}
	switch value := attr.Value.Any().(type) {
	case string:
		return slog.String(attr.Key, hideAddresses(value))
	case error:
		return slog.String(attr.Key, hideAddresses(value.Error()))
	case net.Addr:
		return slog.String(attr.Key, hiddenAddress)
	default:
		return attr
	}
}

func hideAddresses(line string) string {
	return addressPattern.ReplaceAllString(line, hiddenAddress)
}
