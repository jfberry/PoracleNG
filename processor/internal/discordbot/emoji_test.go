package discordbot

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/gamedata"
)

// emojiRESTStub records guild emoji listing, creation and deletion on top of
// the messaging stub. Other REST calls panic on the nil embedded interface.
type emojiRESTStub struct {
	messagingRESTStub
	existing []discord.Emoji
	listed   []snowflake.ID
	created  []discord.EmojiCreate
	deleted  []string // guild/emoji
}

func (s *emojiRESTStub) GetEmojis(guildID snowflake.ID, _ ...rest.RequestOpt) ([]discord.Emoji, error) {
	s.listed = append(s.listed, guildID)
	return s.existing, nil
}

func (s *emojiRESTStub) CreateEmoji(guildID snowflake.ID, ec discord.EmojiCreate, _ ...rest.RequestOpt) (*discord.Emoji, error) {
	s.created = append(s.created, ec)
	return &discord.Emoji{ID: 4242, Name: ec.Name, GuildID: guildID}, nil
}

func (s *emojiRESTStub) DeleteEmoji(guildID, emojiID snowflake.ID, _ ...rest.RequestOpt) error {
	s.deleted = append(s.deleted, guildID.String()+"/"+emojiID.String())
	return nil
}

func TestRunEmojiOperation_UploadBuildsPNGIcon(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\nfake-image-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			_, _ = w.Write([]byte(`{"type":["12.png"]}`))
		case "/type/12.png":
			_, _ = w.Write(png)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stub := &emojiRESTStub{existing: []discord.Emoji{{ID: 900, Name: "poracle_type_grass"}}}
	cfg := &config.Config{}
	cfg.General.ImgURL = srv.URL
	b := &Bot{rest: stub}
	b.Cfg = cfg
	b.GameData = &gamedata.GameData{Util: &gamedata.UtilData{
		Types: map[string]gamedata.TypeDisplay{"Grass": {ID: 12, Emoji: "type-grass"}},
	}}

	replies := b.RunEmojiOperation("222", "333", true, true)

	if len(stub.listed) != 1 || stub.listed[0] != 333 {
		t.Errorf("GetEmojis calls = %v", stub.listed)
	}
	if len(stub.deleted) != 1 || stub.deleted[0] != "333/900" {
		t.Errorf("DeleteEmoji calls = %v", stub.deleted)
	}
	if len(stub.created) != 1 {
		t.Fatalf("CreateEmoji calls = %d, want 1", len(stub.created))
	}
	ec := stub.created[0]
	if ec.Name != "poracle_type_grass" {
		t.Errorf("emoji name = %q", ec.Name)
	}
	if ec.Image.Type != discord.IconTypePNG {
		t.Errorf("icon type = %q, want %q", ec.Image.Type, discord.IconTypePNG)
	}
	if want := base64.StdEncoding.EncodeToString(png); string(ec.Image.Data) != want {
		t.Errorf("icon data = %q, want %q", ec.Image.Data, want)
	}
	// On the wire the image is the same data URI discordgo was given.
	raw, _ := json.Marshal(ec)
	if want := `"image":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(png) + `"`; !strings.Contains(string(raw), want) {
		t.Errorf("EmojiCreate JSON = %s, want it to contain %s", raw, want)
	}

	if len(replies) != 1 || replies[0].Attachment == nil ||
		!strings.Contains(string(replies[0].Attachment.Content), `"type-grass":"<:poracle_type_grass:4242>"`) {
		t.Errorf("replies = %+v", replies)
	}
	var progress []string
	for _, s := range stub.sent {
		if s.channel != 222 {
			t.Errorf("progress sent to %d, want 222", s.channel)
		}
		progress = append(progress, s.msg.Content)
	}
	if len(progress) != 2 || !strings.HasPrefix(progress[0], "Beginning upload of emojis") ||
		progress[1] != "Uploading poracle_type_grass from "+srv.URL+"/type/12.png" {
		t.Errorf("progress messages = %q", progress)
	}
}

func TestRunEmojiOperation_InvalidGuildIsNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	stub := &emojiRESTStub{}
	cfg := &config.Config{}
	cfg.General.ImgURL = srv.URL
	b := &Bot{rest: stub}
	b.Cfg = cfg

	replies := b.RunEmojiOperation("222", "not-a-guild", false, false)

	if len(stub.listed) != 0 {
		t.Errorf("GetEmojis called with an invalid guild ID")
	}
	if len(replies) != 1 || !strings.HasPrefix(replies[0].Text, "Failed to load guild emojis: ") {
		t.Errorf("replies = %+v", replies)
	}
}

func TestSendOneReply_AttachmentRepliesWithReference(t *testing.T) {
	stub := &messagingRESTStub{}
	b := &Bot{rest: stub}

	b.sendOneReply(guildMessage("111", "222", "333", "444"), bot.Reply{
		Text:       "Here's a nice new emoji.json for you!",
		Attachment: &bot.Attachment{Filename: "emoji.json", Content: []byte("{}")},
	})

	if len(stub.sent) != 1 {
		t.Fatalf("sent %d messages, want 1", len(stub.sent))
	}
	got := stub.sent[0]
	if got.channel != 222 || got.files["emoji.json"] != "{}" || got.msg.Content != "Here's a nice new emoji.json for you!" {
		t.Errorf("sent = %+v", got)
	}
	raw, _ := json.Marshal(got.msg.MessageReference)
	if string(raw) != `{"message_id":"111","channel_id":"222","guild_id":"333"}` {
		t.Errorf("reference JSON = %s", raw)
	}
}
