package discordbot

import (
	"encoding/base64"
	"testing"

	"github.com/disgoorg/disgo"
	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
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

// A message carrying a component type the library doesn't know (type 20,
// Dec 2026) once arrived with no author and crashed the handler. Decode the
// gateway frame through disgo's own MESSAGE_CREATE path into the listener
// onMessageCreate uses, and check the author and content survive.
func TestUnknownComponentTypeStillDecodesMessage(t *testing.T) {
	data, err := gateway.UnmarshalEventData([]byte(`{
		"id":"1","channel_id":"2","content":"!tracked",
		"author":{"id":"3","username":"someone"},
		"components":[{"type":20,"id":1},{"type":1,"components":[{"type":20}]}]
	}`), gateway.EventTypeMessageCreate)
	if err != nil {
		t.Fatalf("decode MESSAGE_CREATE: %v", err)
	}

	got := make(chan *message, 1)
	token := base64.RawStdEncoding.EncodeToString([]byte("123")) + ".x.y"
	client, err := disgo.New(token, disgobot.WithEventListenerFunc(recoverHandler("MESSAGE_CREATE",
		func(e *events.MessageCreate) { got <- messageFromEvent(e) })))
	if err != nil {
		t.Fatal(err)
	}
	client.EventManager.HandleGatewayEvent(gateway.New(token, nil, nil), gateway.EventTypeMessageCreate, 1, data)

	select {
	case m := <-got:
		if m == nil || m.Author == nil || m.Author.ID != "3" || m.Author.Username != "someone" || m.Content != "!tracked" {
			t.Fatalf("message not decoded: %+v", m)
		}
	default:
		t.Fatal("MESSAGE_CREATE listener did not run")
	}
}
