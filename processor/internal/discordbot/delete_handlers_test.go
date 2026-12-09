package discordbot

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/humanlock"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// lockCheckingStore wraps the mock store. SetAdminDisable records whether
// the per-human lock was held at the time, and can be made to fail.
type lockCheckingStore struct {
	*store.MockHumanStore
	disableErr  error
	lockHeld    []bool
	disabledIDs []string
}

func (s *lockCheckingStore) SetAdminDisable(id string, disable bool) error {
	acquired := make(chan struct{})
	go func() {
		unlock := humanlock.Lock(id)
		close(acquired)
		unlock()
	}()
	select {
	case <-acquired:
		s.lockHeld = append(s.lockHeld, false)
	case <-time.After(50 * time.Millisecond):
		s.lockHeld = append(s.lockHeld, true)
	}
	if s.disableErr != nil {
		return s.disableErr
	}
	s.disabledIDs = append(s.disabledIDs, id)
	return s.MockHumanStore.SetAdminDisable(id, disable)
}

func newDeleteStore(humans ...*store.Human) *lockCheckingStore {
	m := store.NewMockHumanStore()
	for _, h := range humans {
		m.AddHuman(h)
	}
	return &lockCheckingStore{MockHumanStore: m}
}

// TestDisableDeletedTarget: a deleted channel admin-disables its
// discord:channel row under the per-human lock, triggers a state reload and
// posts an admin notice; a deleted thread does the same for its
// discord:thread row. A row of another type (a user, or a channel when a
// thread was deleted) is left alone, as is an unknown ID, and a store error
// posts no notice and triggers no reload.
func TestDisableDeletedTarget(t *testing.T) {
	for _, tc := range []struct{ humanType, otherType, kind string }{
		{"discord:channel", "discord:thread", "channel"},
		{"discord:thread", "discord:channel", "thread"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			s := newDeleteStore(
				&store.Human{ID: "123", Type: tc.humanType},
				&store.Human{ID: "124", Type: tc.otherType},
				&store.Human{ID: "125", Type: "discord:user"},
			)
			var notices []string
			reloads := 0
			notice := func(m string) { notices = append(notices, m) }
			reload := func() { reloads++ }

			disableDeletedTarget(s, reload, notice, tc.humanType, tc.kind, "123", "alerts")
			if len(s.disabledIDs) != 1 || s.disabledIDs[0] != "123" {
				t.Fatalf("disabled = %v, want [123]", s.disabledIDs)
			}
			if !s.lockHeld[0] {
				t.Error("SetAdminDisable ran without the per-human lock")
			}
			if h, _ := s.Get("123"); h == nil || !h.AdminDisable {
				t.Errorf("row 123 not admin-disabled: %+v", h)
			}
			want := ":wastebasket: Discord " + tc.kind + " `alerts` (`123`) was deleted — auto-disabled the registered tracking row."
			if len(notices) != 1 || notices[0] != want {
				t.Errorf("notices = %q, want %q", notices, want)
			}
			if reloads != 1 {
				t.Errorf("reloads = %d, want 1", reloads)
			}

			// Other type, a user and an unknown ID: nothing happens.
			for _, id := range []string{"124", "125", "999"} {
				disableDeletedTarget(s, reload, notice, tc.humanType, tc.kind, id, "x")
			}
			if len(s.disabledIDs) != 1 || len(notices) != 1 || reloads != 1 {
				t.Errorf("non-matching rows touched: disabled=%v notices=%d reloads=%d", s.disabledIDs, len(notices), reloads)
			}

			// Store error: no notice, no reload.
			s.disableErr = errors.New("db down")
			disableDeletedTarget(s, reload, notice, tc.humanType, tc.kind, "123", "alerts")
			if len(notices) != 1 || reloads != 1 {
				t.Errorf("store error: notices=%d reloads=%d", len(notices), reloads)
			}
		})
	}
}

// With no store nothing happens (and nothing panics); nil reload and notice
// funcs are tolerated.
func TestDisableDeletedTarget_NilDeps(t *testing.T) {
	disableDeletedTarget(nil, func() { t.Error("reload without a store") },
		func(string) { t.Error("notice without a store") }, "discord:channel", "channel", "1", "x")
	s := newDeleteStore(&store.Human{ID: "1", Type: "discord:channel"})
	disableDeletedTarget(s, nil, nil, "discord:channel", "channel", "1", "x")
	if len(s.disabledIDs) != 1 {
		t.Errorf("disabled = %v, want [1]", s.disabledIDs)
	}
}

// The listeners pass the right humans type, the deleted ID and the cached
// name, disable through the store, reload and post the notice.
func TestDeleteListeners_Wiring(t *testing.T) {
	var ch discord.GuildTextChannel
	if err := json.Unmarshal([]byte(`{"id":"300","type":0,"guild_id":"100","name":"alerts"}`), &ch); err != nil {
		t.Fatal(err)
	}
	// 300 is a channel and 301 a thread; 302 is registered as a channel
	// but arrives as a thread delete, so must not be disabled.
	s := newDeleteStore(
		&store.Human{ID: "300", Type: "discord:channel"},
		&store.Human{ID: "301", Type: "discord:thread"},
		&store.Human{ID: "302", Type: "discord:channel"},
	)
	var notices []string
	reloads := 0
	b := &Bot{}
	b.Humans = s
	b.ReloadFunc = func() { reloads++ }
	b.Cfg = &config.Config{}
	b.Cfg.Discord.AdminChannelID = "1"
	b.rest = &noticeStub{notices: &notices}

	b.onChannelDelete(&events.GuildChannelDelete{GenericGuildChannel: &events.GenericGuildChannel{
		ChannelID: 300, Channel: ch, GuildID: 100,
	}})
	var thread discord.GuildThread
	if err := json.Unmarshal([]byte(`{"id":"301","type":12,"guild_id":"100","parent_id":"300","name":"hundo"}`), &thread); err != nil {
		t.Fatal(err)
	}
	b.onThreadDelete(&events.ThreadDelete{GenericThread: &events.GenericThread{
		ThreadID: 301, Thread: thread, GuildID: 100, ParentID: 300,
	}})
	b.onThreadDelete(&events.ThreadDelete{GenericThread: &events.GenericThread{
		ThreadID: 302, GuildID: 100, ParentID: 300,
	}})

	if strings.Join(s.disabledIDs, ",") != "300,301" {
		t.Errorf("disabled = %v, want [300 301]", s.disabledIDs)
	}
	if reloads != 2 {
		t.Errorf("reloads = %d, want 2", reloads)
	}
	if len(notices) != 2 || !strings.Contains(notices[0], "channel `alerts` (`300`)") ||
		!strings.Contains(notices[1], "thread `hundo` (`301`)") {
		t.Errorf("notices = %q", notices)
	}
}

// noticeStub records admin-notice sends.
type noticeStub struct {
	rest.Rest
	notices *[]string
}

func (s *noticeStub) CreateMessage(_ snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	*s.notices = append(*s.notices, m.Content)
	return &discord.Message{}, nil
}
