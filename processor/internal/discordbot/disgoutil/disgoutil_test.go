package disgoutil

import (
	"errors"
	"fmt"
	"testing"

	"github.com/disgoorg/disgo/rest"
	log "github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

func TestParseID_Invalid(t *testing.T) {
	for _, s := range []string{"", "abc", "-1", "99999999999999999999999"} {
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

func TestSlogToLogrus(t *testing.T) {
	hook := test.NewGlobal()
	defer hook.Reset()
	prev := log.GetLevel()
	log.SetLevel(log.DebugLevel)
	defer log.SetLevel(prev)

	NewSlogLogger().Warn("hello", "k", "v")
	NewSlogLogger().Debug("dbg")

	entries := hook.AllEntries()
	if len(entries) != 2 {
		t.Fatalf("entries = %d", len(entries))
	}
	if entries[0].Level != log.WarnLevel || entries[0].Message != "hello" || entries[0].Data["k"] != "v" {
		t.Errorf("bad warn entry: %+v", entries[0])
	}
	if entries[1].Level != log.DebugLevel {
		t.Errorf("bad debug level: %v", entries[1].Level)
	}
}
