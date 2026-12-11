package discordbot

import (
	"encoding/json"
	"io"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
)

type sentMessage struct {
	channel snowflake.ID
	msg     discord.MessageCreate
	files   map[string]string // file name → content, read at send time
}

// messagingRESTStub records message sends, DM channel creation and
// reactions. Any other REST call panics on the nil embedded interface.
type messagingRESTStub struct {
	rest.Rest
	sent      []sentMessage
	dms       []snowflake.ID
	reactions []string
	dmChannel snowflake.ID
}

func (s *messagingRESTStub) CreateMessage(channelID snowflake.ID, mc discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	sm := sentMessage{channel: channelID, msg: mc, files: map[string]string{}}
	for _, f := range mc.Files {
		data, _ := io.ReadAll(f.Reader)
		sm.files[f.Name] = string(data)
	}
	s.sent = append(s.sent, sm)
	return &discord.Message{ID: snowflake.ID(9000 + len(s.sent)), ChannelID: channelID}, nil
}

func (s *messagingRESTStub) CreateDMChannel(userID snowflake.ID, _ ...rest.RequestOpt) (*discord.DMChannel, error) {
	s.dms = append(s.dms, userID)
	var ch discord.DMChannel
	if err := json.Unmarshal([]byte(`{"id":"`+s.dmChannel.String()+`","type":1}`), &ch); err != nil {
		return nil, err
	}
	return &ch, nil
}

func (s *messagingRESTStub) AddReaction(channelID, messageID snowflake.ID, emoji string, _ ...rest.RequestOpt) error {
	s.reactions = append(s.reactions, channelID.String()+"/"+messageID.String()+"/"+emoji)
	return nil
}

func guildMessage(id, channelID, guildID, authorID string) *message {
	return &message{
		ID: id, ChannelID: channelID, GuildID: guildID,
		Author: &messageAuthor{ID: authorID},
	}
}

func TestSendReplies_TextRepliesWithReference(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}

	b.sendReplies(guildMessage("111", "222", "333", "444"), []bot.Reply{{Text: "hello", React: "👌"}})

	if len(stub.reactions) != 1 || stub.reactions[0] != "222/111/👌" {
		t.Errorf("reactions = %v", stub.reactions)
	}
	if len(stub.sent) != 1 {
		t.Fatalf("sent %d messages, want 1", len(stub.sent))
	}
	got := stub.sent[0]
	if got.channel != 222 || got.msg.Content != "hello" {
		t.Errorf("sent %q to %d", got.msg.Content, got.channel)
	}
	ref := got.msg.MessageReference
	if ref == nil || ref.MessageID == nil || *ref.MessageID != 111 ||
		ref.ChannelID == nil || *ref.ChannelID != 222 || ref.GuildID == nil || *ref.GuildID != 333 {
		t.Fatalf("message reference = %+v", ref)
	}
	raw, _ := json.Marshal(ref)
	if string(raw) != `{"message_id":"111","channel_id":"222","guild_id":"333"}` {
		t.Errorf("reference JSON = %s", raw)
	}
}

func TestSendReplies_DMReferenceOmitsGuild(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}

	b.sendReplies(guildMessage("111", "222", "", "444"), []bot.Reply{{Text: "hi"}})

	if len(stub.sent) != 1 {
		t.Fatalf("sent %d messages, want 1", len(stub.sent))
	}
	raw, _ := json.Marshal(stub.sent[0].msg.MessageReference)
	if string(raw) != `{"message_id":"111","channel_id":"222"}` {
		t.Errorf("reference JSON = %s", raw)
	}
}

func TestSendReplies_SyntheticMessageHasNoReference(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}

	b.sendReplies(guildMessage("", "222", "333", "444"), []bot.Reply{{Text: "x", React: "👌"}})

	if len(stub.reactions) != 0 {
		t.Errorf("reacted to a synthetic message: %v", stub.reactions)
	}
	if len(stub.sent) != 1 || stub.sent[0].msg.MessageReference != nil {
		t.Errorf("sent = %+v", stub.sent)
	}
}

func TestSendReplies_DMRedirectFromGuild(t *testing.T) {
	stub := &messagingRESTStub{dmChannel: 777}
	b := &Bot{rest: stub}

	b.sendReplies(guildMessage("111", "222", "333", "444"), []bot.Reply{{Text: "secret", IsDM: true}})

	if len(stub.dms) != 1 || stub.dms[0] != 444 {
		t.Fatalf("DM channels created for %v, want [444]", stub.dms)
	}
	if len(stub.sent) != 1 || stub.sent[0].channel != 777 || stub.sent[0].msg.MessageReference != nil {
		t.Errorf("sent = %+v", stub.sent)
	}
}

func TestSendReplies_AttachmentAndEmbed(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}

	embedJSON := `{"content":"c","embed":{"title":"T","color":255,"fields":[{"name":"a","value":"b","inline":true}]}}`
	b.sendReplies(guildMessage("111", "222", "", "444"), []bot.Reply{
		{Text: "file", Attachment: &bot.Attachment{Filename: "f.txt", Content: []byte("data")}},
		{Embed: json.RawMessage(embedJSON)},
	})

	if len(stub.sent) != 2 {
		t.Fatalf("sent %d messages, want 2", len(stub.sent))
	}
	att := stub.sent[0]
	if att.msg.Content != "file" || att.files["f.txt"] != "data" || att.msg.MessageReference == nil {
		t.Errorf("attachment message = %+v", att)
	}
	em := stub.sent[1].msg
	if em.Content != "c" || len(em.Embeds) != 1 || em.Embeds[0].Title != "T" || em.Embeds[0].Color != 255 ||
		len(em.Embeds[0].Fields) != 1 || em.Embeds[0].Fields[0].Inline == nil || !*em.Embeds[0].Fields[0].Inline {
		t.Errorf("embed message = %+v", em)
	}
	if em.MessageReference == nil {
		t.Error("embed message lost its reference")
	}
}

func TestSendReplies_InvalidChannelSendsNothing(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}

	b.sendReplies(guildMessage("111", "not-a-channel", "", "444"), []bot.Reply{{Text: "x", React: "👌"}})

	if len(stub.sent)+len(stub.reactions) != 0 {
		t.Errorf("REST used for an invalid channel: sent=%v reactions=%v", stub.sent, stub.reactions)
	}
}

func TestReact_EscapesHash(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}
	if err := b.react("1", "2", "#️⃣"); err != nil {
		t.Fatal(err)
	}
	if stub.reactions[0] != "1/2/%23️⃣" {
		t.Errorf("reaction = %q", stub.reactions[0])
	}
}
