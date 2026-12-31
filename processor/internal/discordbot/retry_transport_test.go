package discordbot

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// statusServer answers each request with the next status in seq (the last
// one repeats) and counts the requests it saw, checking each body arrives
// intact.
func statusServer(t *testing.T, wantBody string, seq ...int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(n.Add(1)) - 1
		body, _ := io.ReadAll(r.Body)
		if string(body) != wantBody {
			t.Errorf("attempt %d body = %q, want %q", i+1, body, wantBody)
		}
		if i >= len(seq) {
			i = len(seq) - 1
		}
		w.WriteHeader(seq[i])
		_, _ = w.Write([]byte("status body"))
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func fastRetryClient() *http.Client {
	return &http.Client{Transport: &retry502Transport{
		base:    http.DefaultTransport,
		backoff: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond},
	}}
}

func TestRetry502_GetSucceedsAfterRetries(t *testing.T) {
	srv, n := statusServer(t, "", 502, 502, 200)
	rs, err := fastRetryClient().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Body.Close()
	if rs.StatusCode != 200 || n.Load() != 3 {
		t.Errorf("status=%d attempts=%d, want 200 after 3", rs.StatusCode, n.Load())
	}
}

// A PUT with a body is retried, and the body is replayed each time.
func TestRetry502_PutReplaysBody(t *testing.T) {
	srv, n := statusServer(t, `{"a":1}`, 502, 200)
	rq, _ := http.NewRequest(http.MethodPut, srv.URL, strings.NewReader(`{"a":1}`))
	rs, err := fastRetryClient().Do(rq)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Body.Close()
	if rs.StatusCode != 200 || n.Load() != 2 {
		t.Errorf("status=%d attempts=%d, want 200 after 2", rs.StatusCode, n.Load())
	}
}

func TestRetry502_PostAndPatchNotRetried(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPatch} {
		srv, n := statusServer(t, "x", 502)
		rq, _ := http.NewRequest(method, srv.URL, strings.NewReader("x"))
		rs, err := fastRetryClient().Do(rq)
		if err != nil {
			t.Fatal(err)
		}
		rs.Body.Close()
		if rs.StatusCode != 502 || n.Load() != 1 {
			t.Errorf("%s: status=%d attempts=%d, want 502 after 1", method, rs.StatusCode, n.Load())
		}
	}
}

func TestRetry502_GivesUpAfterFourAttempts(t *testing.T) {
	srv, n := statusServer(t, "", 502)
	rs, err := fastRetryClient().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Body.Close()
	body, _ := io.ReadAll(rs.Body)
	if rs.StatusCode != 502 || n.Load() != 4 || string(body) != "status body" {
		t.Errorf("status=%d attempts=%d body=%q, want readable 502 after 4", rs.StatusCode, n.Load(), body)
	}
}

// Other 5xx statuses are not retried.
func TestRetry502_Only502(t *testing.T) {
	srv, n := statusServer(t, "", 503)
	rs, err := fastRetryClient().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	rs.Body.Close()
	if n.Load() != 1 {
		t.Errorf("attempts=%d, want 1", n.Load())
	}
}

// Cancelling the context during the backoff stops the retries.
func TestRetry502_ContextCancelStops(t *testing.T) {
	srv, n := statusServer(t, "", 502)
	client := &http.Client{Transport: &retry502Transport{
		base:    http.DefaultTransport,
		backoff: []time.Duration{time.Hour, time.Hour, time.Hour},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	rq, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	start := time.Now()
	rs, err := client.Do(rq)
	if err == nil {
		rs.Body.Close()
		t.Fatal("want a context error")
	}
	if time.Since(start) > 5*time.Second || n.Load() != 1 {
		t.Errorf("attempts=%d after %s, want 1 and a prompt return", n.Load(), time.Since(start))
	}
}

// A body that cannot be replayed (no GetBody) is not retried.
func TestRetry502_UnreplayableBodyNotRetried(t *testing.T) {
	srv, n := statusServer(t, "x", 502)
	rq, _ := http.NewRequest(http.MethodPut, srv.URL, io.NopCloser(strings.NewReader("x")))
	rq.GetBody = nil
	rs, err := fastRetryClient().Do(rq)
	if err != nil {
		t.Fatal(err)
	}
	rs.Body.Close()
	if n.Load() != 1 {
		t.Errorf("attempts=%d, want 1", n.Load())
	}
}

// The REST client the bot builds uses the retrying transport.
func TestNewRESTClient_UsesRetryTransport(t *testing.T) {
	r := newRESTClient("Bot x")
	if _, ok := r.HTTPClient().Transport.(*retry502Transport); !ok {
		t.Errorf("transport = %T, want *retry502Transport", r.HTTPClient().Transport)
	}
	if r.HTTPClient().Timeout != 20*time.Second {
		t.Errorf("timeout = %s, want disgo's 20s default", r.HTTPClient().Timeout)
	}
}
