package discordbot

import (
	"testing"

	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"
)

func TestRecoverHandlerSwallowsPanic(t *testing.T) {
	called := false
	h := recoverHandler("TEST", func(_ *events.MessageCreate) {
		called = true
		panic("boom")
	})
	h(&events.MessageCreate{}) // must not panic
	if !called {
		t.Fatal("wrapped handler was not called")
	}
}

// Events that arrive empty (no payload, or before READY) are ignored
// without a panic.
func TestOnMessageCreateIgnoresEmptyMessage(t *testing.T) {
	b := &Bot{}
	b.onMessageCreate(nil)
	b.onMessageCreate(&events.MessageCreate{})
	b.onMessageCreate(&events.MessageCreate{GenericMessage: &events.GenericMessage{}})

	// Before READY there is no bot user to compare authors against.
	c := testCaches()
	b = &Bot{client: &disgobot.Client{Caches: c}}
	b.onMessageCreate(&events.MessageCreate{GenericMessage: &events.GenericMessage{
		Message: discord.Message{ID: 1, Author: discord.User{ID: 3}, Content: "!tracked"},
	}})
}

func TestOnInteractionsIgnoreEmptyEvents(t *testing.T) {
	b := &Bot{}
	b.onApplicationCommand(nil)
	b.onAutocomplete(nil)
	b.onComponentInteraction(nil)
	b.onComponentInteraction(&events.ComponentInteractionCreate{})
}

// The delete and member listeners tolerate empty events.
func TestGuildListenersIgnoreEmptyEvents(t *testing.T) {
	b := &Bot{}
	b.onChannelDelete(nil)
	b.onChannelDelete(&events.GuildChannelDelete{})
	b.onThreadDelete(nil)
	b.onThreadDelete(&events.ThreadDelete{})
	b.onGuildMemberUpdate(nil)
	b.onGuildMemberUpdate(&events.GuildMemberUpdate{})
	b.onGuildMemberRemove(nil)
	b.onGuildMemberRemove(&events.GuildMemberLeave{})
}

// messageFromEvent carries the IDs, content and author across, and a guild
// message keeps its guild.
func TestMessageFromEvent(t *testing.T) {
	guild := snowflake.ID(5)
	m := messageFromEvent(&events.MessageCreate{GenericMessage: &events.GenericMessage{
		MessageID: 1,
		ChannelID: 2,
		GuildID:   &guild,
		Message:   discord.Message{ID: 1, Content: "!tracked", Author: discord.User{ID: 3, Username: "someone", Bot: true}},
	}})
	want := message{ID: "1", ChannelID: "2", GuildID: "5", Content: "!tracked",
		Author: &messageAuthor{ID: "3", Username: "someone", Bot: true}}
	if m == nil || m.ID != want.ID || m.ChannelID != want.ChannelID || m.GuildID != want.GuildID ||
		m.Content != want.Content || *m.Author != *want.Author {
		t.Errorf("message = %+v (author %+v)", m, m.Author)
	}
	dm := messageFromEvent(&events.MessageCreate{GenericMessage: &events.GenericMessage{
		ChannelID: 2, Message: discord.Message{ID: 1, Author: discord.User{ID: 3}},
	}})
	if dm.GuildID != "" {
		t.Errorf("DM guild = %q, want empty", dm.GuildID)
	}
}
