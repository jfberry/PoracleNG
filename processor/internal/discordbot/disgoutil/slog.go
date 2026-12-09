package disgoutil

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	log "github.com/sirupsen/logrus"
)

// NewSlogLogger returns a slog.Logger that writes into the global logrus
// logger, mapping slog levels to the matching logrus levels. Records below
// Info are dropped even when logrus is at debug: disgo's debug output
// includes REST request and response bodies, which carry webhook tokens and
// interaction-token URLs. At Info and above, webhook and interaction tokens
// in string attributes (and errors) are redacted and "body" attributes are
// dropped: disgo logs endpoint URLs at Warn on a 429 and the response body
// at Error when it cannot decode one.
func NewSlogLogger() *slog.Logger {
	return slog.New(&logrusHandler{})
}

type logrusHandler struct {
	attrs  []slog.Attr
	prefix string
}

// minLevel is the lowest slog level forwarded (see NewSlogLogger).
const minLevel = slog.LevelInfo

func (h *logrusHandler) Enabled(_ context.Context, l slog.Level) bool {
	return l >= minLevel && log.IsLevelEnabled(toLogrus(l))
}

func (h *logrusHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level < minLevel {
		return nil
	}
	fields := log.Fields{}
	for _, a := range h.attrs {
		addAttr(fields, "", a)
	}
	r.Attrs(func(a slog.Attr) bool {
		addAttr(fields, h.prefix, a)
		return true
	})
	log.WithFields(fields).Log(toLogrus(r.Level), RedactTokens(r.Message))
	return nil
}

// addAttr flattens a (possibly group) attribute into fields as prefix+key.
func addAttr(fields log.Fields, prefix string, a slog.Attr) {
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		p := prefix
		if a.Key != "" {
			p += a.Key + "."
		}
		for _, ga := range v.Group() {
			addAttr(fields, p, ga)
		}
		return
	}
	if a.Key == "" || a.Key == "body" {
		// disgo logs raw request/response bodies under "body"; they can
		// hold tokens, so they are never forwarded.
		return
	}
	fields[prefix+a.Key] = redactValue(v)
}

// tokenPath matches the token segment of the endpoints whose path carries a
// secret: webhooks (/webhooks/{id}/{token}, interaction follow-ups included)
// and interaction callbacks (/interactions/{id}/{token}).
var tokenPath = regexp.MustCompile(`(/(?:webhooks|interactions)/[0-9]+/)[^/?#\s"']+`)

// RedactTokens replaces the token segment of any webhook or interaction
// endpoint path in s with <redacted>.
func RedactTokens(s string) string {
	if !strings.Contains(s, "/webhooks/") && !strings.Contains(s, "/interactions/") {
		return s
	}
	return tokenPath.ReplaceAllString(s, "${1}<redacted>")
}

// redactValue returns v for logging with tokens redacted: strings directly,
// and errors and Stringers through their text when it contains a token.
func redactValue(v slog.Value) any {
	if v.Kind() == slog.KindString {
		return RedactTokens(v.String())
	}
	val := v.Any()
	var text string
	switch x := val.(type) {
	case error:
		text = x.Error()
	case fmt.Stringer:
		text = x.String()
	default:
		return val
	}
	if r := RedactTokens(text); r != text {
		return r
	}
	return val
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
