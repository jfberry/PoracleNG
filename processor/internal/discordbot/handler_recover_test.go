package discordbot

import (
	"encoding/json"
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestRecoverHandlerSwallowsPanic(t *testing.T) {
	called := false
	h := recoverHandler("TEST", func(_ *discordgo.Session, _ *discordgo.MessageCreate) {
		called = true
		panic("boom")
	})
	h(nil, &discordgo.MessageCreate{}) // must not panic
	if !called {
		t.Fatal("wrapped handler was not called")
	}
}

// A message discordgo could not decode used to arrive with a nil Author and
// crash onMessageCreate (unknown component type 20, Dec 2026).
func TestOnMessageCreateIgnoresUndecodedMessage(t *testing.T) {
	b := &Bot{}
	s := &discordgo.Session{State: discordgo.NewState()}
	s.State.User = &discordgo.User{ID: "bot"}

	b.onMessageCreate(s, &discordgo.MessageCreate{})
	b.onMessageCreate(s, &discordgo.MessageCreate{Message: &discordgo.Message{}})
	b.onMessageCreate(&discordgo.Session{}, &discordgo.MessageCreate{
		Message: &discordgo.Message{Author: &discordgo.User{ID: "u"}},
	})
}

func TestOnInteractionCreateIgnoresUndecodedInteraction(t *testing.T) {
	b := &Bot{}
	b.onInteractionCreate(nil, &discordgo.InteractionCreate{})
	b.onInteractionCreate(nil, nil)
}

// The jfberry/discordgo fork decodes unknown component types instead of
// failing the whole message, so the author still comes through.
func TestUnknownComponentTypeStillDecodesMessage(t *testing.T) {
	var m discordgo.MessageCreate
	err := json.Unmarshal([]byte(`{
		"id":"1","channel_id":"2","content":"!tracked",
		"author":{"id":"3","username":"someone"},
		"components":[{"type":20,"id":1},{"type":1,"components":[{"type":20}]}]
	}`), &m)
	if err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m.Message == nil || m.Author == nil || m.Author.ID != "3" || m.Content != "!tracked" {
		t.Fatalf("message not decoded: %#v", m.Message)
	}
}
