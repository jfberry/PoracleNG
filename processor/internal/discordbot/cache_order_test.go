package discordbot

import (
	"context"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"
	log "github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

// transitionCaches completes guild 200's GUILD_CREATE (added to the cache,
// then its unready flag cleared, as disgo does) right after the first
// Guilds() snapshot is taken.
type transitionCaches struct {
	cache.Caches
	done bool
}

func (c *transitionCaches) Guilds() iter.Seq[discord.CacheGuild] {
	snapshot := slices.Collect(c.Caches.Guilds())
	if !c.done {
		c.done = true
		c.AddGuild(discord.CacheGuild{Guild: discord.Guild{ID: 200, Name: "late"}})
		c.SetGuildUnready(200, false)
	}
	return slices.Values(snapshot)
}

// A guild moving from unready to cached while cachedGuildIDs runs is still
// listed: the unready IDs are read before the cached guilds.
func TestCachedGuildIDs_GuildMidTransition(t *testing.T) {
	c := testCaches()
	c.AddGuild(discord.CacheGuild{Guild: discord.Guild{ID: 100, Name: "home"}})
	c.SetGuildUnready(200, true)
	b := &Bot{client: &disgobot.Client{Caches: &transitionCaches{Caches: c}}}

	got := b.cachedGuildIDs()
	slices.Sort(got)
	if !slices.Equal(got, []string{"100", "200"}) {
		t.Fatalf("cachedGuildIDs = %v, want [100 200]", got)
	}

	// Deduped once the transition is done (cached and no longer unready),
	// and when a guild is both cached and still flagged unready.
	c.SetGuildUnready(snowflake.ID(100), true)
	got = b.cachedGuildIDs()
	slices.Sort(got)
	if !slices.Equal(got, []string{"100", "200"}) {
		t.Fatalf("cachedGuildIDs = %v, want deduped [100 200]", got)
	}
}

// awaitReady returns quietly when ctx ends (shutdown during startup); only
// the timeout warns.
func TestAwaitReady_CtxDoneNoWarning(t *testing.T) {
	hook := test.NewGlobal()
	defer hook.Reset()

	b := &Bot{readyCh: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if b.awaitReady(ctx, time.Minute) {
		t.Fatal("awaitReady = true without READY")
	}
	for _, e := range hook.AllEntries() {
		if strings.Contains(e.Message, "READY not received") {
			t.Fatalf("warning on ctx end: %q", e.Message)
		}
	}

	if b.awaitReady(context.Background(), time.Millisecond) {
		t.Fatal("awaitReady = true without READY")
	}
	warned := false
	for _, e := range hook.AllEntries() {
		warned = warned || (e.Level == log.WarnLevel && strings.Contains(e.Message, "READY not received"))
	}
	if !warned {
		t.Fatal("no warning on timeout")
	}
}
