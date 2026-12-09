package discordbot

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/disgoorg/disgo/rest"

	"github.com/pokemon/poracleng/processor/internal/config"
)

// The REST client is built without any I/O, so the constructor helper can be
// exercised without a gateway connection.
func TestNewRESTClient(t *testing.T) {
	if r := newRESTClient("token"); r == nil {
		t.Fatal("newRESTClient returned nil for a non-empty token")
	}
}

// recordingTransport answers every request with an empty 200 message body
// and records the request paths.
type recordingTransport struct {
	mu    sync.Mutex
	paths []string
}

func (rt *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	rt.mu.Lock()
	rt.paths = append(rt.paths, r.Method+" "+r.URL.Path)
	rt.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"5","channel_id":"42"}`)),
		Request:    r,
	}, nil
}

func (rt *recordingTransport) count() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return len(rt.paths)
}

// Admin notices raised while the processor drains its queues go out after
// the gateway is closed, so Close must leave the REST client usable;
// CloseREST shuts it afterwards.
func TestClose_KeepsRESTUsable(t *testing.T) {
	rt := &recordingTransport{}
	b := &Bot{rest: rest.New(rest.NewClient("token", rest.WithHTTPClient(&http.Client{Transport: rt})))}
	b.Cfg = &config.Config{}
	b.Cfg.Discord.AdminChannelID = "42"

	b.Close()
	b.PostAdminNotice("after gateway close")
	if rt.count() != 1 {
		t.Fatalf("admin notice after Close made %d requests, want 1", rt.count())
	}
	if _, err := b.sendText("42", "direct"); err != nil {
		t.Fatalf("send after Close: %v", err)
	}

	b.CloseREST()
	if _, err := b.sendText("42", "after CloseREST"); !errors.Is(err, rest.ErrRateLimiterClosed) {
		t.Errorf("send after CloseREST err = %v, want ErrRateLimiterClosed", err)
	}
	if rt.count() != 2 {
		t.Errorf("requests = %d, want 2", rt.count())
	}

	// Nil-safe.
	(*Bot)(nil).CloseREST()
	(&Bot{}).CloseREST()
}
