package discordbot

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/disgoorg/disgo/rest"
	"github.com/gorilla/websocket"

	"github.com/pokemon/poracleng/processor/internal/config"
)

// reconnectBot is a Bot with a recording REST client (admin channel 42) and a
// fake connect step that counts calls and blocks until release is closed.
func reconnectBot(t *testing.T) (b *Bot, rt *recordingTransport, calls *atomic.Int32, release chan struct{}) {
	t.Helper()
	rt = &recordingTransport{}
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
func TestOnGatewayClosed_PermanentStopNotifiesAndReconnects(t *testing.T) {
	b, rt, calls, release := reconnectBot(t)

	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014, Text: "disallowed intents"})
	waitFor(t, "reconnect attempt", func() bool { return calls.Load() == 1 })
	if rt.count() != 1 {
		t.Fatalf("admin notices = %d, want 1", rt.count())
	}

	// Still connecting: another stop neither notifies nor starts a loop.
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 1 || rt.count() != 1 {
		t.Fatalf("second close: connect calls %d, notices %d; want 1, 1", calls.Load(), rt.count())
	}

	close(release)
	waitFor(t, "loop to finish", func() bool { return !b.reconnecting.Load() })

	// Once connected, a later permanent stop is handled again.
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4004})
	waitFor(t, "second reconnect", func() bool { return calls.Load() == 2 })
	if rt.count() != 2 {
		t.Fatalf("admin notices = %d, want 2", rt.count())
	}
	b.Close()
}

// Shutdown ends a running reconnect loop.
func TestReconnectLoop_EndsOnClose(t *testing.T) {
	b, _, calls, _ := reconnectBot(t)
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	waitFor(t, "reconnect attempt", func() bool { return calls.Load() == 1 })
	b.Close()
	waitFor(t, "loop to end", func() bool { return !b.reconnecting.Load() })
}

// A close during shutdown posts nothing and does not reconnect.
func TestOnGatewayClosed_DuringShutdownDoesNothing(t *testing.T) {
	b, rt, calls, _ := reconnectBot(t)
	b.Close()
	b.onGatewayClosed(nil, &websocket.CloseError{Code: 4014})
	time.Sleep(50 * time.Millisecond)
	if calls.Load() != 0 || rt.count() != 0 {
		t.Fatalf("connect calls %d, notices %d; want 0, 0", calls.Load(), rt.count())
	}
}

// The reconnect loop retries even an error the startup loop treats as
// permanent (a revoked token or disallowed intents can be fixed without a
// restart), and stops on success.
func TestRetryUntilConnected_RetriesPermanentErrors(t *testing.T) {
	prev := reconnectRetryInterval
	reconnectRetryInterval = time.Millisecond
	defer func() { reconnectRetryInterval = prev }()

	n := 0
	err := retryUntilConnected(context.Background(), func(context.Context) error {
		n++
		if n < 3 {
			return &websocket.CloseError{Code: 4014}
		}
		return nil
	})
	if err != nil || n != 3 {
		t.Fatalf("err %v after %d attempts, want nil after 3", err, n)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := retryUntilConnected(ctx, func(context.Context) error { return nil }); err == nil {
		t.Fatal("cancelled ctx: want an error")
	}
}
