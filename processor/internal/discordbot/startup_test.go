package discordbot

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/gorilla/websocket"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash"
	"github.com/pokemon/poracleng/processor/internal/dts"
)

func TestOpenWithRetryRecoversAtOneMinuteIntervals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var attempts []time.Duration
		err := openWithRetry(context.Background(), func() error {
			attempts = append(attempts, time.Since(start))
			switch len(attempts) {
			case 1:
				return &net.DNSError{Name: "discord.com", IsTemporary: true}
			case 2:
				return &rest.Error{Response: &http.Response{StatusCode: http.StatusServiceUnavailable}}
			default:
				return nil
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		want := []time.Duration{0, time.Minute, 2 * time.Minute}
		if !slices.Equal(attempts, want) {
			t.Fatalf("connection attempts at %v, want %v", attempts, want)
		}
	})
}

func TestOpenWithRetryImmediateSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		attempts := 0
		err := openWithRetry(context.Background(), func() error {
			attempts++
			return nil
		})
		if err != nil || attempts != 1 || time.Since(start) != 0 {
			t.Fatalf("err=%v, attempts=%d, elapsed=%s", err, attempts, time.Since(start))
		}
	})
}

func TestOpenWithRetryCancellation(t *testing.T) {
	t.Run("before first attempt", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := openWithRetry(ctx, func() error {
			t.Fatal("must not connect after cancellation")
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})
	t.Run("during retry wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			time.AfterFunc(10*time.Second, cancel)
			start := time.Now()
			attempts := 0
			err := openWithRetry(ctx, func() error {
				attempts++
				return io.EOF
			})
			if !errors.Is(err, context.Canceled) || attempts != 1 || time.Since(start) != 10*time.Second {
				t.Fatalf("err=%v, attempts=%d, elapsed=%s", err, attempts, time.Since(start))
			}
		})
	})
	t.Run("when connection completes", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		err := openWithRetry(ctx, func() error {
			cancel()
			return nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})
}

func TestOpenWithRetryStopsOnPermanentFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		start := time.Now()
		attempts := 0
		permanentErr := fmt.Errorf("gateway: %w", &websocket.CloseError{Code: 4004})
		err := openWithRetry(ctx, func() error {
			attempts++
			if attempts == 1 {
				return io.EOF
			}
			return permanentErr
		})
		if !errors.Is(err, permanentErr) || attempts != 2 || time.Since(start) != time.Minute {
			t.Fatalf("err=%v, attempts=%d, elapsed=%s", err, attempts, time.Since(start))
		}
	})
}

func TestRetryableGatewayError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"DNS not ready", &net.DNSError{Name: "discord.com", IsTemporary: true}, true},
		{"connection refused", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, true},
		{"connection closed", io.EOF, true},
		{"rate limited", &rest.Error{Response: &http.Response{StatusCode: http.StatusTooManyRequests}}, true},
		{"server unavailable", &rest.Error{Response: &http.Response{StatusCode: http.StatusServiceUnavailable}}, true},
		{"REST error without response", &rest.Error{}, true},
		{"no token", discord.ErrNoBotToken, false},
		{"malformed token", discord.ErrInvalidBotToken, false},
		{"REST unauthorized", &rest.Error{Response: &http.Response{StatusCode: http.StatusUnauthorized}}, false},
		{"REST forbidden", &rest.Error{Response: &http.Response{StatusCode: http.StatusForbidden}}, false},
		{"already connected", discord.ErrGatewayAlreadyConnected, false},
		{"undecodable payload", discord.ErrGatewayPayload, false},
		{"token does not decode", &clientBuildError{err: base64.CorruptInputError(3)}, false},
		{"token ID not a number", &clientBuildError{err: &strconv.NumError{Func: "ParseUint", Num: "x", Err: strconv.ErrSyntax}}, false},
		{"gateway lookup network error", &clientBuildError{err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}, true},
		{"gateway lookup 5xx", &clientBuildError{err: &rest.Error{Response: &http.Response{StatusCode: http.StatusBadGateway}}}, true},
		{"gateway unknown error", &websocket.CloseError{Code: 4000}, true},
		{"gateway session expired", &websocket.CloseError{Code: 4009}, true},
	}
	for _, code := range []int{4004, 4010, 4011, 4012, 4013, 4014} {
		tests = append(tests, struct {
			name string
			err  error
			want bool
		}{fmt.Sprintf("non-reconnectable gateway code %d", code), &websocket.CloseError{Code: code}, false})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, err := range []error{tt.err, fmt.Errorf("connect: %w", tt.err)} {
				if got := retryableGatewayError(err); got != tt.want {
					t.Errorf("retryableGatewayError(%v) = %v, want %v", err, got, tt.want)
				}
			}
		})
	}
}

// TestStartup_SplitBotBadTokenFatal: a token that can't be used fails New
// without retrying (no network: the token doesn't decode), and the startup
// failure is fatal in split-bot mode and only a warning in single-bot mode.
func TestStartup_SplitBotBadTokenFatal(t *testing.T) {
	cfg := &config.Config{BaseDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	start := time.Now()
	b, err := New(ctx, Config{Token: "not.a.token", BotDeps: bot.BotDeps{Cfg: cfg}})
	if err == nil || b != nil {
		t.Fatalf("New = %v, %v; want an error", b, err)
	}
	if retryableGatewayError(err) {
		t.Errorf("bad token classified as retryable: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("New took %s; a bad token must not be retried", time.Since(start))
	}

	for _, tc := range []struct {
		split     bool
		wantFatal bool
	}{{true, true}, {false, false}} {
		var fatal, warn []string
		ReportStartupError(err, tc.split,
			func(f string, a ...any) { fatal = append(fatal, fmt.Sprintf(f, a...)) },
			func(f string, a ...any) { warn = append(warn, fmt.Sprintf(f, a...)) })
		if tc.wantFatal && (len(fatal) != 1 || len(warn) != 0 || !strings.Contains(fatal[0], "command_token")) {
			t.Errorf("split-bot: fatal=%v warn=%v, want one fatal", fatal, warn)
		}
		if !tc.wantFatal && (len(fatal) != 0 || len(warn) != 1) {
			t.Errorf("single-bot: fatal=%v warn=%v, want one warning", fatal, warn)
		}
	}
}

// TestIntents_IncludeGuilds: the gateway New builds asks for GUILDS plus the
// five intents the discordgo bot used.
func TestIntents_IncludeGuilds(t *testing.T) {
	g := gateway.New("token", nil, nil, gatewayConfigOpts("")...)
	want := []gateway.Intents{
		gateway.IntentGuilds,
		gateway.IntentGuildMessages,
		gateway.IntentDirectMessages,
		gateway.IntentGuildMembers,
		gateway.IntentMessageContent,
		gateway.IntentGuildMessageReactions,
	}
	got := g.Intents()
	for _, i := range want {
		if !got.Has(i) {
			t.Errorf("intents %d missing %d", got, i)
		}
	}
	if got != gateway.IntentsNone.Add(want...) {
		t.Errorf("intents = %d, want exactly %d", got, gateway.IntentsNone.Add(want...))
	}
}

// The activity goes into IDENTIFY as online + "Playing <activity>"; with no
// activity there is no presence.
func TestGatewayPresenceInIdentify(t *testing.T) {
	g := gateway.New("token", nil, nil, gatewayConfigOpts("Pokemon GO")...)
	p := g.Presence()
	if p == nil || p.Status != discord.OnlineStatusOnline || len(p.Activities) != 1 ||
		p.Activities[0].Name != "Pokemon GO" || p.Activities[0].Type != discord.ActivityTypeGame {
		t.Errorf("presence = %+v", p)
	}
	if g := gateway.New("token", nil, nil, gatewayConfigOpts("")...); g.Presence() != nil {
		t.Errorf("presence without an activity = %+v, want none", g.Presence())
	}
}

// TestStartupIdentity_ReadsAfterReadyBarrier pins the ordering: the startup
// code reads the bot identity only once READY has reached the cache.
// OpenGateway returns before disgo's READY handler fills the cache, so the
// self user is stored here only after a delay, just before onReady fires —
// as disgo does.
func TestStartupIdentity_ReadsAfterReadyBarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := testCaches()
		b := &Bot{readyCh: make(chan struct{}), client: &disgobot.Client{Caches: c, ApplicationID: 77}}

		type result struct{ appID, name string }
		done := make(chan result, 1)
		go func() {
			appID, name := b.startupIdentity(context.Background(), 30*time.Second)
			done <- result{appID, name}
		}()

		time.Sleep(2 * time.Second) // READY still in flight
		select {
		case r := <-done:
			t.Fatalf("startupIdentity returned before READY: %+v", r)
		default:
		}
		c.SetSelfUser(discord.OAuth2User{User: discord.User{ID: 42, Username: "poracle"}})
		b.onReady(&events.Ready{})
		b.onReady(&events.Ready{}) // a later READY must not panic (close once)

		r := <-done
		if r.appID != "77" || r.name != "poracle" {
			t.Errorf("identity = %+v, want app 77 and name poracle", r)
		}
	})
}

// Without READY the wait gives up after the timeout and startup continues;
// the application ID still comes from the token.
func TestStartupIdentity_TimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &Bot{readyCh: make(chan struct{}), client: &disgobot.Client{Caches: testCaches(), ApplicationID: 77}}
		start := time.Now()
		appID, name := b.startupIdentity(context.Background(), 30*time.Second)
		if time.Since(start) != 30*time.Second || appID != "77" || name != "" {
			t.Errorf("after %s: appID=%q name=%q", time.Since(start), appID, name)
		}
	})
}

// TestAdoptClient_SetsAppIDBeforeOpen: adoptClient (run before OpenGateway)
// stores the client and gives the slash dispatcher the application ID, so
// the interaction listeners never race a later write.
func TestAdoptClient_SetsAppIDBeforeOpen(t *testing.T) {
	b := &Bot{slash: slash.NewDispatcher(slash.Config{Enabled: true})}
	client := &disgobot.Client{ApplicationID: 4242}
	b.adoptClient(client)
	if b.client != client {
		t.Error("client not stored")
	}
	if got := b.slash.AppID(); got != "4242" {
		t.Errorf("slash appID = %q, want 4242", got)
	}

	// No slash dispatcher, or no application ID: nothing to set.
	(&Bot{}).adoptClient(client)
	b = &Bot{slash: slash.NewDispatcher(slash.Config{Enabled: true})}
	b.adoptClient(&disgobot.Client{})
	if got := b.slash.AppID(); got != "" {
		t.Errorf("slash appID = %q, want empty", got)
	}
}

// TestInitReconciliation: the reconciler exists before the gateway opens
// when check_role is on, and not otherwise.
func TestInitReconciliation(t *testing.T) {
	cfg := &config.Config{}
	cfg.Discord.CheckRole = true
	b := &Bot{}
	b.initReconciliation(Config{BotDeps: bot.BotDeps{Cfg: cfg, DTS: &dts.TemplateStore{}}})
	if b.reconciliation == nil {
		t.Error("reconciliation not built with check_role on")
	}

	cfg.Discord.CheckRole = false
	b = &Bot{}
	b.initReconciliation(Config{BotDeps: bot.BotDeps{Cfg: cfg, DTS: &dts.TemplateStore{}}})
	if b.reconciliation != nil {
		t.Error("reconciliation built with check_role off")
	}
}
