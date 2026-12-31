package discordbot

import (
	"encoding/json"
	"slices"
	"testing"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
)

// testCaches builds the cache with the same flags New configures.
func testCaches() cache.Caches {
	return cache.New(cache.WithCaches(gatewayCacheFlags))
}

func TestCacheAccessors_EmptyBeforeReady(t *testing.T) {
	b := &Bot{client: &disgobot.Client{Caches: testCaches()}}

	if got := b.botUserID(); got != "" {
		t.Errorf("botUserID = %q, want empty", got)
	}
	if got := b.botUserName(); got != "" {
		t.Errorf("botUserName = %q, want empty", got)
	}
	if got := b.cachedGuildIDs(); len(got) != 0 {
		t.Errorf("cachedGuildIDs = %v, want empty", got)
	}
	if roles, ok := b.cachedMember("1", "2"); ok || roles != nil {
		t.Errorf("cachedMember = %v, %v, want nil,false", roles, ok)
	}
	if _, ok := b.cachedChannel("3"); ok {
		t.Error("cachedChannel ok = true, want false")
	}
	if _, ok := b.cachedGuildName("1"); ok {
		t.Error("cachedGuildName ok = true, want false")
	}
}

func TestCacheAccessors_NilClient(t *testing.T) {
	b := &Bot{}
	if b.botUserID() != "" || b.botUserName() != "" || len(b.cachedGuildIDs()) != 0 {
		t.Error("nil client must yield empty values")
	}
	if _, ok := b.cachedChannel("3"); ok {
		t.Error("cachedChannel ok on nil client")
	}
	if _, ok := b.cachedMember("1", "2"); ok {
		t.Error("cachedMember ok on nil client")
	}
}

func TestCacheAccessors_Populated(t *testing.T) {
	c := testCaches()
	c.SetSelfUser(discord.OAuth2User{User: discord.User{ID: 42, Username: "poracle"}})
	c.AddGuild(discord.CacheGuild{Guild: discord.Guild{ID: 100, Name: "Home"}})
	c.SetGuildUnready(200, true)

	var ch discord.GuildTextChannel
	if err := json.Unmarshal([]byte(`{"id":"300","type":0,"guild_id":"100","parent_id":"50","name":"x"}`), &ch); err != nil {
		t.Fatal(err)
	}
	c.AddChannel(ch)
	var thread discord.GuildThread
	if err := json.Unmarshal([]byte(`{"id":"301","type":12,"guild_id":"100","parent_id":"300","name":"t"}`), &thread); err != nil {
		t.Fatal(err)
	}
	c.AddChannel(thread)
	c.AddMember(discord.Member{GuildID: 100, User: discord.User{ID: 7}, RoleIDs: []snowflake.ID{9}})
	b := &Bot{client: &disgobot.Client{Caches: c}}

	if b.botUserID() != "42" || b.botUserName() != "poracle" {
		t.Errorf("identity = %q/%q", b.botUserID(), b.botUserName())
	}
	got := b.cachedGuildIDs()
	slices.Sort(got)
	if !slices.Equal(got, []string{"100", "200"}) {
		t.Errorf("cachedGuildIDs = %v, want cached 100 and unready 200", got)
	}
	if name, ok := b.cachedGuildName("100"); !ok || name != "Home" {
		t.Errorf("cachedGuildName = %q, %v", name, ok)
	}
	if roles, ok := b.cachedMember("100", "7"); !ok || !slices.Equal(roles, []string{"9"}) {
		t.Errorf("cachedMember = %v, %v", roles, ok)
	}
	gotCh, ok := b.cachedChannel("300")
	if !ok || gotCh.ID != "300" || gotCh.ParentID != "50" || gotCh.GuildID != "100" {
		t.Errorf("cachedChannel = %+v, %v", gotCh, ok)
	}
	gotThread, ok := b.cachedChannel("301")
	if !ok || gotThread.ParentID != "300" {
		t.Errorf("cached thread = %+v, %v", gotThread, ok)
	}
	// An ID that is not a snowflake is a miss, never a panic.
	if _, ok := b.cachedChannel("not-an-id"); ok {
		t.Error("invalid channel ID hit the cache")
	}
	if _, ok := b.cachedMember("100", "bad"); ok {
		t.Error("invalid user ID hit the cache")
	}
}
