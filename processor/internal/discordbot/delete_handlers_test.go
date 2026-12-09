package discordbot

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/config"
)

// fakeExecer records Exec calls and reports rows rows affected.
type fakeExecer struct {
	queries []string
	args    [][]any
	rows    int64
	err     error
}

func (f *fakeExecer) Exec(query string, args ...any) (sql.Result, error) {
	f.queries = append(f.queries, query)
	f.args = append(f.args, args)
	if f.err != nil {
		return nil, f.err
	}
	return fakeResult(f.rows), nil
}

type fakeResult int64

func (r fakeResult) LastInsertId() (int64, error) { return 0, nil }
func (r fakeResult) RowsAffected() (int64, error) { return int64(r), nil }

// TestOnChannelDelete_DisablesRegistered: a deleted channel admin-disables
// its discord:channel row and posts an admin notice; a deleted thread does
// the same for its discord:thread row. No notice when nothing was
// registered, and none on a DB error.
func TestOnChannelDelete_DisablesRegistered(t *testing.T) {
	for _, tc := range []struct{ humanType, kind string }{
		{"discord:channel", "channel"},
		{"discord:thread", "thread"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			db := &fakeExecer{rows: 1}
			var notices []string
			disableDeletedTarget(db, func(s string) { notices = append(notices, s) }, tc.humanType, tc.kind, "123", "alerts")

			if len(db.queries) != 1 || !strings.HasPrefix(db.queries[0], "UPDATE humans SET admin_disable = 1") {
				t.Fatalf("queries = %v", db.queries)
			}
			if got := db.args[0]; len(got) != 2 || got[0] != "123" || got[1] != tc.humanType {
				t.Errorf("args = %v, want [123 %s]", got, tc.humanType)
			}
			want := ":wastebasket: Discord " + tc.kind + " `alerts` (`123`) was deleted — auto-disabled the registered tracking row."
			if len(notices) != 1 || notices[0] != want {
				t.Errorf("notices = %q, want %q", notices, want)
			}

			db = &fakeExecer{rows: 0}
			notices = nil
			disableDeletedTarget(db, func(s string) { notices = append(notices, s) }, tc.humanType, tc.kind, "123", "alerts")
			if len(db.queries) != 1 || len(notices) != 0 {
				t.Errorf("unregistered: queries=%d notices=%v", len(db.queries), notices)
			}

			db = &fakeExecer{err: errors.New("db down")}
			disableDeletedTarget(db, func(s string) { notices = append(notices, s) }, tc.humanType, tc.kind, "123", "alerts")
			if len(notices) != 0 {
				t.Errorf("DB error posted a notice: %v", notices)
			}
		})
	}
}

// With no DB nothing happens (and nothing panics).
func TestDisableDeletedTarget_NoDB(t *testing.T) {
	disableDeletedTarget(nil, func(string) { t.Error("notice without a DB") }, "discord:channel", "channel", "1", "x")
	b := &Bot{}
	if b.dbExecer() != nil {
		t.Error("dbExecer must be a nil interface without a DB")
	}
}

// The listeners pass the right humans type, the deleted ID and the cached
// name to the helper.
func TestDeleteListeners_Wiring(t *testing.T) {
	var ch discord.GuildTextChannel
	if err := json.Unmarshal([]byte(`{"id":"300","type":0,"guild_id":"100","name":"alerts"}`), &ch); err != nil {
		t.Fatal(err)
	}
	db := &fakeExecer{rows: 1}
	var notices []string
	b := &Bot{db: db}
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

	if len(db.args) != 2 {
		t.Fatalf("exec calls = %v", db.args)
	}
	if db.args[0][0] != "300" || db.args[0][1] != "discord:channel" {
		t.Errorf("channel delete args = %v", db.args[0])
	}
	if db.args[1][0] != "301" || db.args[1][1] != "discord:thread" {
		t.Errorf("thread delete args = %v", db.args[1])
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
