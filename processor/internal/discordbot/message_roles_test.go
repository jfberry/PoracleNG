package discordbot

import (
	"slices"
	"testing"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/snowflake/v2"
)

// A guild message authorises with the roles its MESSAGE_CREATE member
// carries, not a cache entry that may predate a role revoked while the bot
// was disconnected (disgo keeps members across a fresh session).
func TestMessageRoles_GuildMessageUsesMessageMember(t *testing.T) {
	c := testCaches()
	c.AddMember(discord.Member{GuildID: 100, User: discord.User{ID: 7}, RoleIDs: []snowflake.ID{9}})
	b := &Bot{client: &disgobot.Client{Caches: c}}

	guild := snowflake.ID(100)
	m := messageFromEvent(&events.MessageCreate{GenericMessage: &events.GenericMessage{
		MessageID: 1, ChannelID: 2, GuildID: &guild,
		Message: discord.Message{ID: 1, Author: discord.User{ID: 7},
			Member: &discord.Member{RoleIDs: []snowflake.ID{10}}},
	}})
	if got, want := b.messageRoles(m), []string{"10", "100"}; !slices.Equal(got, want) {
		t.Fatalf("roles = %v, want the message's %v (cache holds stale 9)", got, want)
	}

	// A member with no roles is still authoritative: only @everyone.
	m.MemberRoles = nil
	if got, want := b.messageRoles(m), []string{"100"}; !slices.Equal(got, want) {
		t.Fatalf("roles = %v, want %v", got, want)
	}

	// No member on the message (synthesised, webhook): the cache is used.
	m.HasMember = false
	if got, want := b.messageRoles(m), []string{"9", "100"}; !slices.Equal(got, want) {
		t.Fatalf("roles without a message member = %v, want cached %v", got, want)
	}
}

// READY drops the cached members of every guild it lists, so roles revoked
// while disconnected are not read from the old session's cache.
func TestOnReady_ClearsCachedMembersOfReadyGuilds(t *testing.T) {
	c := testCaches()
	c.AddMember(discord.Member{GuildID: 100, User: discord.User{ID: 7}, RoleIDs: []snowflake.ID{9}})
	c.AddMember(discord.Member{GuildID: 200, User: discord.User{ID: 7}, RoleIDs: []snowflake.ID{9}})
	c.AddMember(discord.Member{GuildID: 300, User: discord.User{ID: 7}, RoleIDs: []snowflake.ID{9}})
	b := &Bot{readyCh: make(chan struct{}), client: &disgobot.Client{Caches: c}}

	b.onReady(&events.Ready{EventReady: gateway.EventReady{
		Guilds: []discord.UnavailableGuild{{ID: 100}, {ID: 200}},
	}})
	for _, g := range []string{"100", "200"} {
		if _, ok := b.cachedMember(g, "7"); ok {
			t.Errorf("guild %s member still cached after READY", g)
		}
	}
	if _, ok := b.cachedMember("300", "7"); !ok {
		t.Error("guild 300 (not in READY) lost its member")
	}

	// A second READY (re-identify) clears again.
	c.AddMember(discord.Member{GuildID: 100, User: discord.User{ID: 7}, RoleIDs: []snowflake.ID{9}})
	b.onReady(&events.Ready{EventReady: gateway.EventReady{Guilds: []discord.UnavailableGuild{{ID: 100}}}})
	if _, ok := b.cachedMember("100", "7"); ok {
		t.Error("member still cached after a second READY")
	}
}
