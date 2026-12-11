package discordbot

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// TestCleanupDeadThreadsUnder verifies that when a master/parent channel is
// confirmed gone in Discord, the keep-alive sweeper deletes the orphaned
// thread humans rows AND purges them from both in-process caches — so the
// next sweep no longer walks the dead parent and the warning stops firing.
func TestCleanupDeadThreadsUnder(t *testing.T) {
	const deadMaster = "deadMaster"
	const liveMaster = "liveMaster"

	humans := store.NewMockHumanStore()
	for _, id := range []string{"t1", "t2", "t3", "t4"} {
		humans.AddHuman(&store.Human{ID: id, Type: bot.TypeDiscordThread})
	}

	tmpDir := t.TempDir()

	// threadCache: t1, t2 live under the dead master; t3 under a live master.
	tc := newThreadCache(filepath.Join(tmpDir, "config", ".cache", "autocreate-threads.json"))
	tc.ensureMaster("g1", deadMaster)
	tc.upsertThread(deadMaster, threadCacheEntry{ThreadID: "t1", Label: "a"})
	tc.upsertThread(deadMaster, threadCacheEntry{ThreadID: "t2", Label: "b"})
	tc.ensureMaster("g1", liveMaster)
	tc.upsertThread(liveMaster, threadCacheEntry{ThreadID: "t3", Label: "c"})

	// autocreate-sync cache: t4 hosted under a channel whose ID is the dead master.
	as := newAutocreateSyncer()
	as.cache = autocreateCache{
		"rule1": &autocreateRuleState{
			Fences: map[string]*autocreateFenceState{
				"fence1": {
					ChannelID:  deadMaster,
					ChannelIDs: map[string]string{"chan": deadMaster},
					ThreadIDs:  map[string]map[string]string{"chan": {"d": "t4"}},
				},
			},
		},
	}

	b := &Bot{
		Humans: humans, Cfg: &config.Config{BaseDir: tmpDir},
		threadCache:    tc,
		autocreateSync: as,
	}
	k := &threadKeepAlive{bot: b}

	parents := map[string]string{
		"t1": deadMaster, "t2": deadMaster, "t4": deadMaster, "t3": liveMaster,
	}
	managed := map[string]bool{"t1": true, "t2": true, "t3": true, "t4": true}

	k.cleanupDeadThreadsUnder(deadMaster, parents, managed)

	// Rows under the dead master are deleted; the live-master row survives.
	for _, id := range []string{"t1", "t2", "t4"} {
		if h, _ := humans.Get(id); h != nil {
			t.Errorf("thread %s should have been deleted but still exists", id)
		}
	}
	if h, _ := humans.Get("t3"); h == nil {
		t.Errorf("thread t3 under live master should not have been deleted")
	}

	// threadCache: dead master section removed, live master untouched.
	if _, ok := tc.master(deadMaster); ok {
		t.Errorf("threadCache still has dead master %s", deadMaster)
	}
	if _, ok := tc.master(liveMaster); !ok {
		t.Errorf("threadCache lost live master %s", liveMaster)
	}

	// autocreate-sync cache: the thread under the dead channel is purged.
	if fs := as.cache["rule1"].Fences["fence1"]; len(fs.ThreadIDs) != 0 {
		t.Errorf("autocreate cache still has threads under dead parent: %v", fs.ThreadIDs)
	}
}

func TestThreadKeepAliveDuration_RespectsConfig(t *testing.T) {
	if d := keepAliveTickerDuration(0); d != 0 {
		t.Errorf("0 → 0 (disabled), got %v", d)
	}
	if d := keepAliveTickerDuration(24); d != 24*time.Hour {
		t.Errorf("24 → 24h, got %v", d)
	}
	if d := keepAliveTickerDuration(200); d != 168*time.Hour {
		t.Errorf("200 → clamped to 168h, got %v", d)
	}
	if d := keepAliveTickerDuration(-5); d != 0 {
		t.Errorf("-5 → 0, got %v", d)
	}
}

type archivedCall struct {
	channel snowflake.ID
	before  time.Time
	limit   int
}

type channelEdit struct {
	channel snowflake.ID
	body    string
}

// keepAliveRESTStub serves archived-thread pages and records unarchive
// edits. Any other REST call panics on the nil embedded interface.
type keepAliveRESTStub struct {
	rest.Rest
	pages    []*discord.GetThreads
	pageErr  error
	calls    []archivedCall
	edits    []channelEdit
	channels map[snowflake.ID]string // GetChannel JSON by ID
	gets     []snowflake.ID
}

func (s *keepAliveRESTStub) GetPrivateArchivedThreads(channelID snowflake.ID, before time.Time, limit int, _ ...rest.RequestOpt) (*discord.GetThreads, error) {
	s.calls = append(s.calls, archivedCall{channelID, before, limit})
	if s.pageErr != nil {
		return nil, s.pageErr
	}
	if len(s.pages) == 0 {
		return &discord.GetThreads{}, nil
	}
	p := s.pages[0]
	s.pages = s.pages[1:]
	return p, nil
}

func (s *keepAliveRESTStub) UpdateChannel(channelID snowflake.ID, update discord.ChannelUpdate, _ ...rest.RequestOpt) (discord.Channel, error) {
	raw, err := json.Marshal(update)
	if err != nil {
		return nil, err
	}
	s.edits = append(s.edits, channelEdit{channelID, string(raw)})
	return nil, nil
}

func (s *keepAliveRESTStub) GetChannel(channelID snowflake.ID, _ ...rest.RequestOpt) (discord.Channel, error) {
	s.gets = append(s.gets, channelID)
	raw, ok := s.channels[channelID]
	if !ok {
		return nil, &rest.Error{Code: 10003, Response: &http.Response{StatusCode: 404}}
	}
	var ch discord.UnmarshalChannel
	if err := json.Unmarshal([]byte(raw), &ch); err != nil {
		return nil, err
	}
	return ch.Channel, nil
}

// TestRevivePrivateArchived_UnarchivesManagedThreads pages through two
// pages of archived private threads, unarchives only the managed ones with
// a {"archived":false} edit (what discordgo's ChannelEdit sent), and pages
// with before = the oldest archive timestamp of the previous page.
func TestRevivePrivateArchived_UnarchivesManagedThreads(t *testing.T) {
	stub := &keepAliveRESTStub{pages: []*discord.GetThreads{
		{HasMore: true, Threads: []discord.GuildThread{
			guildThread(t, "601", "222", "2026-12-01T10:00:00Z"),
			guildThread(t, "602", "222", "2026-11-30T09:00:00Z"),
		}},
		{HasMore: false, Threads: []discord.GuildThread{
			guildThread(t, "603", "222", "2026-11-20T08:00:00Z"),
		}},
	}}
	k := &threadKeepAlive{bot: &Bot{rest: stub}}
	managed := map[string]bool{"601": true, "603": true}
	k.revivePrivateArchived(context.Background(), "222", managed, map[string]string{"601": "222", "603": "222"})

	if len(stub.calls) != 2 {
		t.Fatalf("archived calls = %d, want 2", len(stub.calls))
	}
	if c := stub.calls[0]; c.channel != 222 || !c.before.IsZero() || c.limit != 100 {
		t.Errorf("first call = %+v, want channel 222, no before, limit 100", c)
	}
	wantBefore := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	if c := stub.calls[1]; c.channel != 222 || !c.before.Equal(wantBefore) || c.limit != 100 {
		t.Errorf("second call = %+v, want before %v", c, wantBefore)
	}
	if len(stub.edits) != 2 || stub.edits[0].channel != 601 || stub.edits[1].channel != 603 {
		t.Fatalf("edits = %+v, want 601 then 603", stub.edits)
	}
	for _, e := range stub.edits {
		if e.body != `{"archived":false}` {
			t.Errorf("edit body for %d = %s, want {\"archived\":false}", e.channel, e.body)
		}
	}
}

// TestRevivePrivateArchived_MissingTimestampStops: a page whose oldest
// thread has no archive timestamp ends paging (discordgo stopped on nil
// metadata) instead of re-requesting the first page forever.
func TestRevivePrivateArchived_MissingTimestampStops(t *testing.T) {
	stub := &keepAliveRESTStub{pages: []*discord.GetThreads{
		{HasMore: true, Threads: []discord.GuildThread{guildThread(t, "601", "222", "")}},
		{HasMore: true, Threads: []discord.GuildThread{guildThread(t, "601", "222", "")}},
	}}
	k := &threadKeepAlive{bot: &Bot{rest: stub}}
	k.revivePrivateArchived(context.Background(), "222", map[string]bool{}, nil)
	if len(stub.calls) != 1 {
		t.Errorf("archived calls = %d, want 1", len(stub.calls))
	}
}

func deadParentBot(t *testing.T, stub rest.Rest) (*Bot, *store.MockHumanStore) {
	t.Helper()
	humans := store.NewMockHumanStore()
	humans.AddHuman(&store.Human{ID: "601", Type: bot.TypeDiscordThread})
	humans.AddHuman(&store.Human{ID: "602", Type: bot.TypeDiscordThread})
	tmp := t.TempDir()
	b := &Bot{
		rest:           stub,
		Humans:         humans,
		Cfg:            &config.Config{BaseDir: tmp},
		threadCache:    newThreadCache(filepath.Join(tmp, "threads.json")),
		autocreateSync: newAutocreateSyncer(),
	}
	return b, humans
}

// TestRevivePrivateArchived_404CleansUpDeadParent: an HTTP 404 from the
// archived-thread listing deletes the managed threads under that parent.
func TestRevivePrivateArchived_404CleansUpDeadParent(t *testing.T) {
	stub := &keepAliveRESTStub{pageErr: &rest.Error{Code: 10003, Response: &http.Response{StatusCode: 404}}}
	b, humans := deadParentBot(t, stub)
	k := &threadKeepAlive{bot: b}
	k.revivePrivateArchived(context.Background(), "222", map[string]bool{"601": true, "602": true}, map[string]string{"601": "222", "602": "999"})
	if h, _ := humans.Get("601"); h != nil {
		t.Error("thread 601 under the dead parent should be deleted")
	}
	if h, _ := humans.Get("602"); h == nil {
		t.Error("thread 602 under another parent must survive")
	}
	if len(stub.edits) != 0 {
		t.Errorf("edits = %v, want none", stub.edits)
	}
}

// TestRevivePrivateArchived_OtherErrorKeepsThreads: a non-404 failure only
// warns.
func TestRevivePrivateArchived_OtherErrorKeepsThreads(t *testing.T) {
	stub := &keepAliveRESTStub{pageErr: &rest.Error{Code: 50001, Response: &http.Response{StatusCode: 403}}}
	b, humans := deadParentBot(t, stub)
	k := &threadKeepAlive{bot: b}
	k.revivePrivateArchived(context.Background(), "222", map[string]bool{"601": true}, map[string]string{"601": "222"})
	if h, _ := humans.Get("601"); h == nil {
		t.Error("thread 601 must survive a 403")
	}
}

// TestRevivePrivateArchived_InvalidParentIsNotFound: a parent ID that is
// not a snowflake is skipped with a warning: no request, and no cleanup
// (its threads survive).
func TestRevivePrivateArchived_InvalidParentIsNotFound(t *testing.T) {
	stub := &keepAliveRESTStub{}
	b, humans := deadParentBot(t, stub)
	k := &threadKeepAlive{bot: b}
	k.revivePrivateArchived(context.Background(), "bogus", map[string]bool{"601": true}, map[string]string{"601": "bogus"})
	if len(stub.calls) != 0 {
		t.Errorf("archived calls = %d, want 0", len(stub.calls))
	}
	if h, _ := humans.Get("601"); h == nil {
		t.Error("thread 601 under an unparseable parent must not be deleted")
	}
	if len(stub.edits) != 0 {
		t.Errorf("edits = %v, want none", stub.edits)
	}
}

// TestSweep_LooksUpUncachedThreadParent: a managed thread neither cache
// knows is resolved with GetChannel, and its parent is walked.
func TestSweep_LooksUpUncachedThreadParent(t *testing.T) {
	stub := &keepAliveRESTStub{
		channels: map[snowflake.ID]string{
			601: `{"id":"601","type":12,"guild_id":"333","parent_id":"222","name":"th","thread_metadata":{"archived":true,"auto_archive_duration":10080,"archive_timestamp":"2026-12-01T10:00:00Z","locked":false}}`,
		},
		pages: []*discord.GetThreads{{Threads: []discord.GuildThread{guildThread(t, "601", "222", "2026-12-01T10:00:00Z")}}},
	}
	b, _ := deadParentBot(t, stub)
	k := &threadKeepAlive{bot: b}
	k.sweep(context.Background())

	// 601 is found via GetChannel; 602 isn't on Discord (404) and is skipped.
	if len(stub.gets) != 2 {
		t.Errorf("GetChannel calls = %v, want 601 and 602", stub.gets)
	}
	if len(stub.calls) != 1 || stub.calls[0].channel != 222 {
		t.Fatalf("archived calls = %+v, want one for 222", stub.calls)
	}
	if len(stub.edits) != 1 || stub.edits[0].channel != 601 || stub.edits[0].body != `{"archived":false}` {
		t.Errorf("edits = %+v, want one unarchive of 601", stub.edits)
	}
}
