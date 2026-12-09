package discordbot

import (
	"errors"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// TestPopulateInteractionResponseData covers the three shapes the
// button response render can produce: plain text, single-embed JSON
// (legacy "embed" key), and multi-embed JSON ("embeds" array). The
// click handler hands a string to respondEphemeral; this helper has
// to route the bytes into Content vs Embeds[] so Discord renders
// them properly.
func TestPopulateInteractionResponseData(t *testing.T) {
	t.Run("plain text → Content", func(t *testing.T) {
		var d discord.MessageCreate
		populateInteractionResponseData(&d, "📍 51.27, 1.06")
		if d.Content != "📍 51.27, 1.06" {
			t.Errorf("Content: got %q", d.Content)
		}
		if len(d.Embeds) != 0 {
			t.Errorf("Embeds: got %d, want 0", len(d.Embeds))
		}
	})

	t.Run("single embed JSON → Embeds[0]", func(t *testing.T) {
		var d discord.MessageCreate
		populateInteractionResponseData(&d, `{"embed":{"title":"PVP for Dunsparce","color":2031120}}`)
		if d.Content != "" {
			t.Errorf("Content should be empty for embed-only response, got %q", d.Content)
		}
		if len(d.Embeds) != 1 {
			t.Fatalf("Embeds: got %d, want 1", len(d.Embeds))
		}
		if d.Embeds[0].Title != "PVP for Dunsparce" {
			t.Errorf("Embed title: got %q", d.Embeds[0].Title)
		}
	})

	t.Run("multi-embed JSON → Embeds slice", func(t *testing.T) {
		var d discord.MessageCreate
		populateInteractionResponseData(&d, `{"embeds":[{"title":"A"},{"title":"B"}]}`)
		if len(d.Embeds) != 2 {
			t.Fatalf("Embeds: got %d, want 2", len(d.Embeds))
		}
	})

	t.Run("content + embed JSON populates both", func(t *testing.T) {
		var d discord.MessageCreate
		populateInteractionResponseData(&d, `{"content":"hi","embed":{"title":"x"}}`)
		if d.Content != "hi" {
			t.Errorf("Content: got %q", d.Content)
		}
		if len(d.Embeds) != 1 {
			t.Errorf("Embeds: got %d, want 1", len(d.Embeds))
		}
	})

	t.Run("malformed JSON falls back to Content", func(t *testing.T) {
		var d discord.MessageCreate
		populateInteractionResponseData(&d, `{this isn't valid`)
		// Falls back to raw content so the operator can see the
		// broken render output rather than getting an empty response.
		if d.Content != `{this isn't valid` {
			t.Errorf("Content: got %q", d.Content)
		}
	})

	t.Run("hex color is coerced via NormalizeAndExtractImage", func(t *testing.T) {
		// DTS templates commonly emit "#1EFF00" style colors; Discord
		// rejects string colors and needs an int. This test pins that
		// we run through delivery.NormalizeAndExtractImage so the
		// coercion happens before the embed is decoded.
		var d discord.MessageCreate
		populateInteractionResponseData(&d, `{"embed":{"title":"x","color":"#1EFF00"}}`)
		if len(d.Embeds) != 1 {
			t.Fatalf("Embeds: got %d, want 1", len(d.Embeds))
		}
		// 0x1EFF00 = 2031360
		if d.Embeds[0].Color != 2031360 {
			t.Errorf("Color: got %d, want 2031360 (0x1EFF00)", d.Embeds[0].Color)
		}
	})

	t.Run("embed timestamp is kept", func(t *testing.T) {
		var d discord.MessageCreate
		populateInteractionResponseData(&d, `{"embed":{"title":"x","timestamp":"2026-01-02T03:04:05Z"}}`)
		if len(d.Embeds) != 1 || d.Embeds[0].Timestamp == nil {
			t.Fatalf("embeds = %+v", d.Embeds)
		}
	})
}

// recordedResponse is one call to an interaction event's responder.
type recordedResponse struct {
	typ  discord.InteractionResponseType
	data discord.InteractionResponseData
}

func recorder(out *[]recordedResponse) func(discord.InteractionResponseType, discord.InteractionResponseData, ...rest.RequestOpt) error {
	return func(typ discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
		*out = append(*out, recordedResponse{typ, data})
		return nil
	}
}

// threadRESTStub answers the thread-member REST calls.
type threadRESTStub struct {
	rest.Rest
	member bool
	addErr error
	added  []string
}

func (s *threadRESTStub) GetThreadMember(threadID, userID snowflake.ID, _ bool, _ ...rest.RequestOpt) (*discord.ThreadMember, error) {
	if !s.member {
		return nil, errors.New("404")
	}
	return &discord.ThreadMember{}, nil
}

func (s *threadRESTStub) AddThreadMember(threadID, userID snowflake.ID, _ ...rest.RequestOpt) error {
	s.added = append(s.added, threadID.String()+"/"+userID.String())
	return s.addErr
}

// joinClick is a thread-join button click in guild 5 by user 30, with the
// given permissions in the master channel 222.
func joinClick(t *testing.T, perms string, respond func(discord.InteractionResponseType, discord.InteractionResponseData, ...rest.RequestOpt) error) *componentClick {
	t.Helper()
	return componentFromEvent(componentEvent(t, `{"id":"1","application_id":"2","type":3,"token":"t","guild_id":"5",
		"channel":{"id":"222","type":0,"guild_id":"5"},"channel_id":"222",
		"member":{"user":{"id":"30","username":"u"},"roles":[],"permissions":"`+perms+`"},
		"message":{"id":"9001","channel_id":"222","content":""},
		"data":{"component_type":2,"custom_id":"poracle:thread:222:601:join"}}`, respond))
}

// The thread-join picker answers every outcome with an ephemeral message in
// the initial interaction response.
func TestHandleComponent_ThreadJoin(t *testing.T) {
	const viewChannel = "1024"
	cases := []struct {
		name      string
		perms     string
		member    bool
		addErr    error
		want      string
		wantAdded int
	}{
		{"no access", "0", false, nil, "🙅 You don't have access to this channel.", 0},
		{"already member", viewChannel, true, nil, "👌 You're already in this thread.", 0},
		{"add fails", viewChannel, false, errors.New("boom"), "❌ Couldn't add you to the thread — please try again later.", 1},
		{"joined", viewChannel, false, nil, "✅ Joined.", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &threadRESTStub{member: tc.member, addErr: tc.addErr}
			b := &Bot{rest: stub, clickCooldown: newClickCooldownMap()}
			var got []recordedResponse
			b.handleComponent(joinClick(t, tc.perms, recorder(&got)))

			if len(got) != 1 || got[0].typ != discord.InteractionResponseTypeCreateMessage {
				t.Fatalf("responses = %+v, want one message", got)
			}
			m, ok := got[0].data.(discord.MessageCreate)
			if !ok || m.Content != tc.want || m.Flags != discord.MessageFlagEphemeral {
				t.Errorf("response = %#v, want ephemeral %q", got[0].data, tc.want)
			}
			if len(stub.added) != tc.wantAdded || (tc.wantAdded == 1 && stub.added[0] != "601/30") {
				t.Errorf("added = %v", stub.added)
			}
		})
	}
}

// A poracle alert button with no snapshot store answers "expired",
// ephemerally, without reaching the thread-join handler.
func TestHandleComponent_ButtonWithoutSnapshotsIsExpired(t *testing.T) {
	b := &Bot{clickCooldown: newClickCooldownMap()}
	var got []recordedResponse
	c := componentFromEvent(componentEvent(t, `{"id":"1","application_id":"2","type":3,"token":"t",
		"channel":{"id":"555","type":1},"channel_id":"555","user":{"id":"30","username":"u"},
		"message":{"id":"9001","channel_id":"555","content":""},
		"data":{"component_type":2,"custom_id":"poracle:btn:mute"}}`, recorder(&got)))
	b.handleComponent(c)
	if len(got) != 1 {
		t.Fatalf("responses = %+v", got)
	}
	if m, ok := got[0].data.(discord.MessageCreate); !ok || m.Flags != discord.MessageFlagEphemeral || m.Content == "" {
		t.Errorf("response = %#v", got[0].data)
	}
}
