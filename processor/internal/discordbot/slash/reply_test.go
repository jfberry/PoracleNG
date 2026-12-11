package slash

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
)

func TestRenderInitialIsAlwaysEphemeral(t *testing.T) {
	// All slash replies are ephemeral. Reply.IsDM=true triggers DM, not non-ephemeral.
	payload := renderInitial(bot.Reply{Text: "hello"})
	if payload.Content != "hello" {
		t.Errorf("content=%q", payload.Content)
	}
	if payload.Flags != discord.MessageFlagEphemeral {
		t.Error("expected ephemeral")
	}
}

func TestRenderRepliesLongTextSplits(t *testing.T) {
	long := strings.Repeat("x", 2500)
	chunks := splitReplyText(long)
	if len(chunks) < 2 {
		t.Errorf("expected >1 chunk, got %d", len(chunks))
	}
	for _, c := range chunks {
		if len(c) > 2000 {
			t.Errorf("chunk too long: %d", len(c))
		}
	}
}

// sendToDM's early-return guard: a caller with no user ID (an interaction
// with neither member nor user) fails without a request or a panic.
func TestSendToDMRejectsMissingUser(t *testing.T) {
	dm := &fakeDM{}
	if err := sendToDM(dm, "", bot.Reply{Text: "x"}); err == nil {
		t.Error("expected an error for an empty user")
	}
	if err := sendToDM(dm, "not-a-snowflake", bot.Reply{Text: "x"}); err == nil {
		t.Error("expected an error for an invalid user ID")
	}
	if dm.opened != 0 || len(dm.sent) != 0 {
		t.Errorf("REST used: opened=%d sent=%v", dm.opened, dm.sent)
	}
}

// fakeResponder records what the dispatcher sends back for one interaction.
type fakeResponder struct {
	deferred  int
	edits     []discord.MessageUpdate
	followups []discord.MessageCreate
	choices   [][]discord.AutocompleteChoice
	editErr   error
}

func (f *fakeResponder) deferEphemeral() error { f.deferred++; return nil }
func (f *fakeResponder) editOriginal(m discord.MessageUpdate) error {
	f.edits = append(f.edits, m)
	return f.editErr
}
func (f *fakeResponder) followup(m discord.MessageCreate) error {
	f.followups = append(f.followups, m)
	return nil
}
func (f *fakeResponder) autocomplete(c []discord.AutocompleteChoice) error {
	f.choices = append(f.choices, c)
	return nil
}

// fakeDM records DM channel opens and sends.
type fakeDM struct {
	opened int
	sent   []string
}

func (f *fakeDM) CreateDMChannel(userID snowflake.ID, _ ...rest.RequestOpt) (*discord.DMChannel, error) {
	f.opened++
	var ch discord.DMChannel
	if err := json.Unmarshal([]byte(`{"id":"500","type":1}`), &ch); err != nil {
		return nil, err
	}
	return &ch, nil
}

func (f *fakeDM) CreateMessage(channelID snowflake.ID, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	f.sent = append(f.sent, channelID.String()+":"+m.Content)
	return &discord.Message{}, nil
}

// The first reply edits the deferred response; later ones are ephemeral
// follow-ups. A DM reply goes to the user's DM channel, with a "sent to DM"
// confirmation as the edit.
func TestSend_EditThenEphemeralFollowups(t *testing.T) {
	r := &fakeResponder{}
	dm := &fakeDM{}
	err := Send(r, dm, "42", []bot.Reply{
		{Text: "secret", IsDM: true},
		{Text: "one"},
		{Text: "two"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dm.sent) != 1 || dm.sent[0] != "500:secret" {
		t.Errorf("DM sends = %v", dm.sent)
	}
	if len(r.edits) != 1 || r.edits[0].Content == nil || *r.edits[0].Content != "✅ Sent to DM" {
		t.Fatalf("edits = %+v", r.edits)
	}
	if len(r.followups) != 2 || r.followups[0].Content != "one" || r.followups[1].Content != "two" {
		t.Fatalf("followups = %+v", r.followups)
	}
	for _, f := range r.followups {
		if f.Flags != discord.MessageFlagEphemeral {
			t.Errorf("follow-up %q is not ephemeral", f.Content)
		}
	}
}

// An edit with only text leaves embeds untouched (nil, not an empty list).
func TestSend_TextEditOmitsEmbeds(t *testing.T) {
	r := &fakeResponder{}
	if err := Send(r, nil, "42", []bot.Reply{{Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if len(r.edits) != 1 || *r.edits[0].Content != "hi" || r.edits[0].Embeds != nil || r.edits[0].Files != nil {
		t.Errorf("edit = %+v", r.edits)
	}
}

// /area overview returns a Reply with Text + ImageURL — the slash sender
// must produce a single embed payload carrying both, not drop the image.
// We don't fetch the URL in this test (would hit the network); we let
// DownloadImage fail and assert the fallback URL-embed path.
func TestBuildReplyPayloadsImageURLFallback(t *testing.T) {
	// http://localhost:1/no-such-port is unreachable so DownloadImage
	// fails and we exercise the URL-embed fallback. The reply still has
	// to produce an embed with the URL set.
	payloads := buildReplyPayloads(bot.Reply{
		Text:     "Your areas: London",
		ImageURL: "http://localhost:1/area-overview.png",
	})
	if len(payloads) != 1 {
		t.Fatalf("expected 1 payload, got %d", len(payloads))
	}
	p := payloads[0]
	if len(p.embeds) != 1 {
		t.Fatalf("expected 1 embed, got %d", len(p.embeds))
	}
	embed := p.embeds[0]
	if embed.Description != "Your areas: London" {
		t.Errorf("embed description=%q, want text", embed.Description)
	}
	if embed.Image == nil || embed.Image.URL == "" {
		t.Errorf("embed has no image URL: %+v", embed)
	}
	if p.content != "" {
		t.Errorf("content should be empty when text rides in the embed; got %q", p.content)
	}
}

func TestBuildReplyPayloadsPlainTextChunks(t *testing.T) {
	r := bot.Reply{Text: strings.Repeat("x", 2500)}
	payloads := buildReplyPayloads(r)
	if len(payloads) < 2 {
		t.Errorf("expected ≥2 chunks for 2500-byte text, got %d", len(payloads))
	}
	for _, p := range payloads {
		if len(p.content) > 2000 {
			t.Errorf("chunk too long: %d", len(p.content))
		}
		if len(p.embeds) != 0 || len(p.files) != 0 {
			t.Errorf("plain text payload should not have embeds/files: %+v", p)
		}
	}
}

func TestBuildReplyPayloadsAttachment(t *testing.T) {
	// A Reply with an Attachment (e.g. a long !tracked list) becomes a single
	// payload carrying the file plus the text as message content.
	r := bot.Reply{
		Text:       "your list is long — see attached",
		Attachment: &bot.Attachment{Filename: "tracked.txt", Content: []byte("row1\nrow2\nrow3")},
	}
	payloads := buildReplyPayloads(r)
	if len(payloads) != 1 {
		t.Fatalf("expected 1 payload, got %d", len(payloads))
	}
	p := payloads[0]
	if len(p.files) != 1 || p.files[0].Name != "tracked.txt" {
		t.Fatalf("expected one tracked.txt file, got %+v", p.files)
	}
	if p.content != "your list is long — see attached" {
		t.Errorf("content=%q, want the attach message", p.content)
	}
}

func TestBuildReplyPayloadsEmbedJSON(t *testing.T) {
	// A raw Embed JSON blob (used by /track confirmations etc.) is
	// parsed and reflected as a Discord MessageEmbed in the payload.
	raw := []byte(`{"content":"hi","embed":{"title":"Tracked","description":"ok"}}`)
	payloads := buildReplyPayloads(bot.Reply{Embed: raw})
	if len(payloads) != 1 {
		t.Fatalf("expected 1 payload, got %d", len(payloads))
	}
	p := payloads[0]
	if p.content != "hi" {
		t.Errorf("content=%q, want hi", p.content)
	}
	if len(p.embeds) != 1 || p.embeds[0].Title != "Tracked" {
		t.Errorf("embed parse failed: %+v", p.embeds)
	}
}

func TestBuildReplyPayloadsEmptyReplyReturnsNothing(t *testing.T) {
	if got := buildReplyPayloads(bot.Reply{}); len(got) != 0 {
		t.Errorf("expected no payloads for empty reply, got %+v", got)
	}
}
