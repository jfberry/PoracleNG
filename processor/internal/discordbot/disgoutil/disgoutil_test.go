package disgoutil

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/rest"
	log "github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

func TestParseID_Invalid(t *testing.T) {
	for _, s := range []string{"", "abc", "-1", "0", "99999999999999999999999"} {
		if _, ok := ParseID(s); ok {
			t.Errorf("ParseID(%q) ok=true, want false", s)
		}
	}
}

func TestParseID_RoundTrip(t *testing.T) {
	id, ok := ParseID("123456789012345678")
	if !ok {
		t.Fatal("expected ok")
	}
	if got := IDString(id); got != "123456789012345678" {
		t.Errorf("IDString = %q", got)
	}
}

func TestRESTErrorCode(t *testing.T) {
	e := &rest.Error{Code: 50007}
	if got := RESTErrorCode(e); got != 50007 {
		t.Errorf("got %d", got)
	}
	if got := RESTErrorCode(errors.New("x")); got != 0 {
		t.Errorf("got %d", got)
	}
	if got := RESTErrorCode(fmt.Errorf("wrap: %w", e)); got != 50007 {
		t.Errorf("wrapped got %d", got)
	}
	if got := RESTErrorCode(nil); got != 0 {
		t.Errorf("nil got %d", got)
	}
}

func TestRESTStatus(t *testing.T) {
	e := &rest.Error{Code: 10003, Response: &http.Response{StatusCode: 404}}
	if got := RESTStatus(fmt.Errorf("wrap: %w", e)); got != 404 {
		t.Errorf("wrapped got %d", got)
	}
	if got := RESTStatus(&rest.Error{Code: 10003}); got != 0 {
		t.Errorf("no response got %d", got)
	}
	if got := RESTStatus(errors.New("x")); got != 0 {
		t.Errorf("plain error got %d", got)
	}
	if got := RESTStatus(nil); got != 0 {
		t.Errorf("nil got %d", got)
	}
}

func TestSlogToLogrus(t *testing.T) {
	hook := test.NewGlobal()
	defer hook.Reset()
	prev := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	defer log.SetLevel(prev)

	l := NewSlogLogger()
	l.Warn("hello", "k", "v")
	l.Debug("dbg")
	l.Info("inf")
	l.Error("err")
	l.With("k", "v").WithGroup("g").Info("child", "x", 1, slog.Group("sub", "y", 2), "", "skipped")

	// The Debug record is dropped (TestSlogDropsDisgoDebug).
	e := hook.AllEntries()
	if len(e) != 4 {
		t.Fatalf("entries = %d", len(e))
	}
	want := []log.Level{log.WarnLevel, log.InfoLevel, log.ErrorLevel, log.InfoLevel}
	for i, w := range want {
		if e[i].Level != w {
			t.Errorf("entry %d level = %v, want %v", i, e[i].Level, w)
		}
	}
	if e[0].Message != "hello" || e[0].Data["k"] != "v" {
		t.Errorf("bad warn entry: %+v", e[0])
	}
	d := e[3].Data
	if d["k"] != "v" || d["g.x"] != int64(1) || d["g.sub.y"] != int64(2) {
		t.Errorf("bad child fields: %v", d)
	}
	if _, ok := d["g."]; ok {
		t.Errorf("empty key not skipped: %v", d)
	}
	if len(d) != 3 {
		t.Errorf("unexpected fields: %v", d)
	}

	hook.Reset()
	log.SetLevel(log.WarnLevel)
	l.Info("dropped")
	if n := len(hook.AllEntries()); n != 0 {
		t.Errorf("below-level record not dropped: %d", n)
	}
}

// disgo's debug records carry REST request and response bodies (webhook
// tokens, interaction-token URLs), so the bridge forwards nothing below Info,
// even when logrus is at debug.
func TestSlogDropsDisgoDebug(t *testing.T) {
	hook := test.NewGlobal()
	defer hook.Reset()
	prev := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	defer log.SetLevel(prev)

	l := NewSlogLogger()
	if l.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("Debug enabled with logrus at debug")
	}
	l.Debug("request", "body", `{"token":"secret"}`)
	l.Log(context.Background(), slog.LevelDebug-4, "trace")
	if n := len(hook.AllEntries()); n != 0 {
		t.Fatalf("debug records forwarded: %+v", hook.AllEntries())
	}
	l.Info("inf")
	if e := hook.AllEntries(); len(e) != 1 || e[0].Level != log.InfoLevel || e[0].Message != "inf" {
		t.Fatalf("info record: %+v", e)
	}
}

// Warn and Error records from disgo can carry interaction and webhook
// endpoint URLs (a 429, an unmarshal failure). The bridge redacts the token
// path segment in every string attribute and drops body attributes.
func TestSlogRedactsTokens(t *testing.T) {
	hook := test.NewGlobal()
	defer hook.Reset()

	l := NewSlogLogger()
	l.Warn("rate limit exceeded",
		slog.String("endpoint", "https://discord.com/api/v10/webhooks/1234/aW50ZXJhY3Rpb246c2VjcmV0/messages/@original"),
		slog.Int("retry_after", 2))
	l.Error("error unmarshalling response body",
		slog.Any("err", errors.New("bad json")),
		slog.String("endpoint", "https://discord.com/api/v10/interactions/5678/tok.en-SECRET_1/callback?with_response=true"),
		slog.String("code", "200 OK"),
		slog.String("body", `{"token":"secret"}`))
	l.WithGroup("g").Error("nested", slog.Group("req", slog.String("url", "/webhooks/1/SECRET2"), slog.String("body", "x")))
	l.With(slog.String("endpoint", "/interactions/9/SECRET3/callback")).Warn("with attrs")

	e := hook.AllEntries()
	if len(e) != 4 {
		t.Fatalf("entries = %d", len(e))
	}
	for _, entry := range e {
		for k, v := range entry.Data {
			s := fmt.Sprint(v)
			for _, secret := range []string{"aW50ZXJhY3Rpb246c2VjcmV0", "tok.en-SECRET_1", "SECRET2", "SECRET3", `"token"`} {
				if strings.Contains(s, secret) {
					t.Errorf("%q: field %s leaks %q: %s", entry.Message, k, secret, s)
				}
			}
			if k == "body" || strings.HasSuffix(k, ".body") {
				t.Errorf("%q: body field %s forwarded", entry.Message, k)
			}
		}
	}
	if got := e[0].Data["endpoint"]; got != "https://discord.com/api/v10/webhooks/1234/<redacted>/messages/@original" {
		t.Errorf("webhook endpoint = %v", got)
	}
	if got := e[1].Data["endpoint"]; got != "https://discord.com/api/v10/interactions/5678/<redacted>/callback?with_response=true" {
		t.Errorf("interaction endpoint = %v", got)
	}
	if e[0].Data["retry_after"] != int64(2) || e[1].Data["code"] != "200 OK" {
		t.Errorf("other fields changed: %v / %v", e[0].Data, e[1].Data)
	}
	if got := e[2].Data["g.req.url"]; got != "/webhooks/1/<redacted>" {
		t.Errorf("grouped url = %v", got)
	}
}
