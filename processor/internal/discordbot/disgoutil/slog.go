package disgoutil

import (
	"context"
	"log/slog"

	log "github.com/sirupsen/logrus"
)

// NewSlogLogger returns a slog.Logger that writes into the global logrus
// logger, mapping slog levels to the matching logrus levels.
func NewSlogLogger() *slog.Logger {
	return slog.New(&logrusHandler{})
}

type logrusHandler struct {
	attrs  []slog.Attr
	prefix string
}

func (h *logrusHandler) Enabled(_ context.Context, l slog.Level) bool {
	return log.IsLevelEnabled(toLogrus(l))
}

func (h *logrusHandler) Handle(_ context.Context, r slog.Record) error {
	fields := log.Fields{}
	for _, a := range h.attrs {
		fields[a.Key] = a.Value.Resolve().Any()
	}
	r.Attrs(func(a slog.Attr) bool {
		fields[h.prefix+a.Key] = a.Value.Resolve().Any()
		return true
	})
	log.WithFields(fields).Log(toLogrus(r.Level), r.Message)
	return nil
}

func (h *logrusHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := *h
	n.attrs = append(append([]slog.Attr(nil), h.attrs...), prefixed(h.prefix, attrs)...)
	return &n
}

func (h *logrusHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	n := *h
	n.prefix = h.prefix + name + "."
	return &n
}

func prefixed(prefix string, attrs []slog.Attr) []slog.Attr {
	if prefix == "" {
		return attrs
	}
	out := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		a.Key = prefix + a.Key
		out[i] = a
	}
	return out
}

func toLogrus(l slog.Level) log.Level {
	switch {
	case l >= slog.LevelError:
		return log.ErrorLevel
	case l >= slog.LevelWarn:
		return log.WarnLevel
	case l >= slog.LevelInfo:
		return log.InfoLevel
	default:
		return log.DebugLevel
	}
}
