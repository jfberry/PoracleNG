package discordbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/gorilla/websocket"

	"github.com/pokemon/poracleng/processor/internal/config"
)

// noticeTransport answers every request like recordingTransport and records
// each message's content.
type noticeTransport struct {
	mu       sync.Mutex
	contents []string
}

func (t *noticeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body struct {
		Content string `json:"content"`
	}
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
	}
	t.mu.Lock()
	t.contents = append(t.contents, body.Content)
	t.mu.Unlock()
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`{"id":"5","channel_id":"42"}`)),
		Request:    r,
	}, nil
}

func (t *noticeTransport) notices() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.contents)
}

// fastReconnect replaces the reconnect sleep with one that records the
// requested delays and returns at once (unless ctx has ended).
func fastReconnect(t *testing.T) func() []time.Duration {
	t.Helper()
	var mu sync.Mutex
	var delays []time.Duration
	prev := reconnectSleep
	reconnectSleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		delays = append(delays, d)
		mu.Unlock()
		return ctx.Err()
	}
	t.Cleanup(func() { reconnectSleep = prev })
	return func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(delays)
	}
}

// reconnectBot is a Bot with a notice-recording REST client (admin channel
// 42) and a fake connect step that counts calls and blocks until release is
// closed.
func reconnectBot(t *testing.T) (b *Bot, rt *noticeTransport, calls *atomic.Int32, release chan struct{}) {
	t.Helper()
	fastReconnect(t)
	rt = &noticeTransport{}
	b = &Bot{
		rest:   rest.New(rest.NewClient("token", rest.WithHTTPClient(&http.Client{Transport: rt}))),
		stopCh: make(chan struct{}),
	}
	b.Cfg = &config.Config{}
	b.Cfg.Discord.AdminChannelID = "42"
	calls = &atomic.Int32{}
	release = make(chan struct{})
	b.connect = func(ctx context.Context) error {
		calls.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}
	return b, rt, calls, release
}

// assertNoticeOrder checks each notice contains the matching word.
func assertNoticeOrder(t *testing.T, notices []string, words ...string) {
	t.Helper()
	if len(notices) != len(words) {
		t.Fatalf("notices = %q, want %v", notices, words)
	}
	for i, w := range words {
		if !strings.Contains(notices[i], w) {
			t.Fatalf("notice %d = %q, want %q", i, notices[i], w)
		}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A permanent gateway stop posts one admin notice and starts the connect
// loop again; a second stop while that loop runs starts no second loop.
// Reconnecting posts a recovery notice.
func TestOnGatewayClosed_PermanentStopNotifiesAndReconnects(t *testing.T) {
	b, rt, calls, release := reconnectBot(t)

	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014, Text: "disallowed intents"})
	waitFor(t, "reconnect attempt", func() bool { return calls.Load() == 1 })
	n := rt.notices()
	if len(n) != 1 || !strings.Contains(n[0], "close code 4014: disallowed intents") ||
		!strings.Contains(n[0], "member-event reconciliation") || !strings.Contains(n[0], "periodic role sync") {
		t.Fatalf("stop notice = %q", n)
	}

	// Still connecting: another stop neither notifies nor starts a loop.
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 1 || len(rt.notices()) != 1 {
		t.Fatalf("second close: connect calls %d, notices %q; want 1 call, 1 notice", calls.Load(), rt.notices())
	}

	close(release)
	waitFor(t, "loop to finish", func() bool { return !b.reconnectRunning() })
	// The stop that arrived while the loop ran is not dropped: one more
	// connect, with its own stop and recovery notices.
	if c := calls.Load(); c != 2 {
		t.Fatalf("connect calls = %d, want 2 (pending stop re-checked)", c)
	}
	assertNoticeOrder(t, rt.notices(), "stopped", "reconnected", "stopped", "reconnected")

	// Once connected, a later permanent stop is handled again.
	before := len(rt.notices())
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4004})
	waitFor(t, "another reconnect", func() bool { return calls.Load() == 3 })
	waitFor(t, "loop to finish", func() bool { return !b.reconnectRunning() })
	if got := len(rt.notices()) - before; got != 2 {
		t.Fatalf("notices for the later stop = %d, want stop + recovery", got)
	}
	b.Close()
}

// A stop that arrives after a successful connect but before the loop has
// finished is not lost: the loop connects again.
func TestReconnectLoop_StopRightAfterConnectIsNotLost(t *testing.T) {
	b, rt, _, _ := reconnectBot(t)
	var calls atomic.Int32
	b.connect = func(context.Context) error {
		if calls.Add(1) == 1 {
			// Connected, and the new session stops for good at once.
			b.onGatewayClosed(nil, &websocket.CloseError{Code: 4013})
		}
		return nil
	}
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	waitFor(t, "second connect", func() bool { return calls.Load() == 2 })
	waitFor(t, "loop to finish", func() bool { return !b.reconnectRunning() })
	if calls.Load() != 2 {
		t.Fatalf("connect calls = %d, want 2", calls.Load())
	}
	assertNoticeOrder(t, rt.notices(), "stopped", "reconnected", "stopped", "reconnected")
	b.Close()
}

// Shutdown ends a running reconnect loop, without a recovery notice.
func TestReconnectLoop_EndsOnClose(t *testing.T) {
	b, rt, calls, _ := reconnectBot(t)
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	waitFor(t, "reconnect attempt", func() bool { return calls.Load() == 1 })
	b.Close()
	waitFor(t, "loop to end", func() bool { return !b.reconnectRunning() })
	if n := rt.notices(); len(n) != 1 {
		t.Fatalf("notices = %q, want only the stop notice", n)
	}
}

// A close during shutdown posts nothing and does not reconnect.
func TestOnGatewayClosed_DuringShutdownDoesNothing(t *testing.T) {
	b, rt, calls, _ := reconnectBot(t)
	b.Close()
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 0 || len(rt.notices()) != 0 {
		t.Fatalf("connect calls %d, notices %q; want 0, none", calls.Load(), rt.notices())
	}
}

// The reconnect backoff starts at reconnectRetryInterval and doubles up to
// reconnectMaxInterval. A stop or failure that spends an IDENTIFY without
// connecting (close codes 4010-4014, an undecodable payload) waits the cap
// from the start: Discord resets a token after ~1000 IDENTIFYs a day.
func TestReconnectBackoff(t *testing.T) {
	if reconnectRetryInterval != time.Minute || reconnectMaxInterval != 10*time.Minute {
		t.Fatalf("intervals = %s / %s, want 1m / 10m", reconnectRetryInterval, reconnectMaxInterval)
	}
	var got []time.Duration
	var d time.Duration
	for range 7 {
		d = reconnectBackoff(d, errors.New("network down"))
		got = append(got, d)
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	if !slices.Equal(got, want) {
		t.Fatalf("backoff = %v, want %v", got, want)
	}
	for _, code := range []int{4010, 4011, 4012, 4013, 4014} {
		if d := reconnectBackoff(0, &websocket.CloseError{Code: code}); d != reconnectMaxInterval {
			t.Errorf("close %d: first delay %s, want the cap", code, d)
		}
	}
	if d := reconnectBackoff(0, fmt.Errorf("open: %w", discord.ErrGatewayPayload)); d != reconnectMaxInterval {
		t.Errorf("payload error: first delay %s, want the cap", d)
	}
	if d := reconnectBackoff(0, &websocket.CloseError{Code: 4004}); d != reconnectRetryInterval {
		t.Errorf("close 4004: first delay %s, want %s", d, reconnectRetryInterval)
	}
}

// retryUntilConnected waits before every attempt, backing off from the stop
// that started it; it retries even errors the startup loop treats as
// permanent, and stops on success or ctx's end.
func TestRetryUntilConnected_BacksOff(t *testing.T) {
	delays := fastReconnect(t)
	n := 0
	err := retryUntilConnected(context.Background(), errors.New("stop"), func(context.Context) error {
		n++
		if n < 6 {
			return &websocket.CloseError{Code: 4004}
		}
		return nil
	})
	if err != nil || n != 6 {
		t.Fatalf("err %v after %d attempts, want nil after 6", err, n)
	}
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	if got := delays(); !slices.Equal(got, want) {
		t.Fatalf("delays = %v, want %v", got, want)
	}

	// A disallowed-intents stop and failures wait the cap every time.
	delays = fastReconnect(t)
	n = 0
	_ = retryUntilConnected(context.Background(), &websocket.CloseError{Code: 4014}, func(context.Context) error {
		n++
		if n < 3 {
			return &websocket.CloseError{Code: 4014}
		}
		return nil
	})
	if got := delays(); !slices.Equal(got, []time.Duration{10 * time.Minute, 10 * time.Minute, 10 * time.Minute}) {
		t.Fatalf("delays after 4014 = %v, want the cap each time", got)
	}

	// Already connected counts as connected.
	if err := retryUntilConnected(context.Background(), nil, func(context.Context) error {
		return discord.ErrGatewayAlreadyConnected
	}); err != nil {
		t.Fatalf("already connected: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := retryUntilConnected(ctx, nil, func(context.Context) error { return nil }); err == nil {
		t.Fatal("cancelled ctx: want an error")
	}
}
