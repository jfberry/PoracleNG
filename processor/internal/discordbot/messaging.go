package discordbot

import (
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

// Message helpers over the disgo REST client. They take Poracle's string IDs;
// an ID that is not a valid snowflake yields an errUnknownID error and no
// request.

// sendMessage posts msg to channelID.
func (b *Bot) sendMessage(channelID string, msg discord.MessageCreate) (*discord.Message, error) {
	ids, err := parseIDs(channelID)
	if err != nil {
		return nil, err
	}
	return b.rest.CreateMessage(ids[0], msg)
}

// sendText posts plain text to channelID.
func (b *Bot) sendText(channelID, text string) (*discord.Message, error) {
	return b.sendMessage(channelID, discord.MessageCreate{Content: text})
}

// deleteMessage deletes one message.
func (b *Bot) deleteMessage(channelID, messageID string) error {
	ids, err := parseIDs(channelID, messageID)
	if err != nil {
		return err
	}
	return b.rest.DeleteMessage(ids[0], ids[1])
}

// react adds the bot's reaction to a message. emoji is a unicode emoji or a
// "name:id" guild emoji. disgo puts it into the URL path unescaped, so '#'
// (as in #️⃣) is escaped here, as discordgo did, to keep it out of the
// fragment.
func (b *Bot) react(channelID, messageID, emoji string) error {
	ids, err := parseIDs(channelID, messageID)
	if err != nil {
		return err
	}
	return b.rest.AddReaction(ids[0], ids[1], strings.ReplaceAll(emoji, "#", "%23"))
}

// dmChannelID opens (or reuses) the DM channel with userID and returns its ID.
func (b *Bot) dmChannelID(userID string) (string, error) {
	ids, err := parseIDs(userID)
	if err != nil {
		return "", err
	}
	ch, err := b.rest.CreateDMChannel(ids[0])
	if err != nil {
		return "", err
	}
	if ch == nil {
		return "", fmt.Errorf("discord: DM channel for %s: empty response", userID)
	}
	return disgoutil.IDString(ch.ID()), nil
}

// replyReference builds a reply reference to a message. It is nil when the
// message or channel ID is not a valid snowflake (Discord rejects a
// reference without a message ID); an empty or invalid guild ID is omitted.
func replyReference(messageID, channelID, guildID string) *discord.MessageReference {
	mID, ok := disgoutil.ParseID(messageID)
	if !ok {
		return nil
	}
	cID, ok := disgoutil.ParseID(channelID)
	if !ok {
		return nil
	}
	ref := &discord.MessageReference{MessageID: &mID, ChannelID: &cID}
	if gID, ok := disgoutil.ParseID(guildID); ok {
		ref.GuildID = &gID
	}
	return ref
}

// embedTimestampLayouts are the timestamp forms accepted from reply JSON:
// RFC 3339, a numeric zone without a colon, and no zone (read as UTC).
var embedTimestampLayouts = []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05"}

func parseEmbedTimestamp(s string) (time.Time, bool) {
	for _, layout := range embedTimestampLayouts {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}

// embedFromDiscordgo converts a discordgo embed field by field. disgo keeps
// the timestamp as a time; one that doesn't parse is dropped (with a
// warning) rather than dropping the embed. A footer with no text is left
// out: discordgo omitted the empty text and Discord requires it.
func embedFromDiscordgo(e *discordgo.MessageEmbed) discord.Embed {
	out := discord.Embed{
		URL:         e.URL,
		Type:        discord.EmbedType(e.Type),
		Title:       e.Title,
		Description: e.Description,
		Color:       e.Color,
	}
	if e.Timestamp != "" {
		if ts, ok := parseEmbedTimestamp(e.Timestamp); ok {
			out.Timestamp = &ts
		} else {
			log.Warnf("discord bot: embed timestamp %q not recognised, dropped", e.Timestamp)
		}
	}
	if f := e.Footer; f != nil && f.Text != "" {
		out.Footer = &discord.EmbedFooter{Text: f.Text, IconURL: f.IconURL, ProxyIconURL: f.ProxyIconURL}
	}
	if i := e.Image; i != nil {
		out.Image = &discord.EmbedResource{URL: i.URL, ProxyURL: i.ProxyURL, Width: i.Width, Height: i.Height}
	}
	if t := e.Thumbnail; t != nil {
		out.Thumbnail = &discord.EmbedResource{URL: t.URL, ProxyURL: t.ProxyURL, Width: t.Width, Height: t.Height}
	}
	if v := e.Video; v != nil {
		out.Video = &discord.EmbedResource{URL: v.URL, Width: v.Width, Height: v.Height}
	}
	if p := e.Provider; p != nil {
		out.Provider = &discord.EmbedProvider{Name: p.Name, URL: p.URL}
	}
	if a := e.Author; a != nil {
		out.Author = &discord.EmbedAuthor{Name: a.Name, URL: a.URL, IconURL: a.IconURL, ProxyIconURL: a.ProxyIconURL}
	}
	for _, f := range e.Fields {
		if f == nil {
			continue
		}
		field := discord.EmbedField{Name: f.Name, Value: f.Value}
		if f.Inline {
			inline := true
			field.Inline = &inline
		}
		out.Fields = append(out.Fields, field)
	}
	return out
}

// embedsFromDiscordgo converts a list of discordgo embeds, skipping nils.
func embedsFromDiscordgo(in []*discordgo.MessageEmbed) []discord.Embed {
	out := make([]discord.Embed, 0, len(in))
	for _, e := range in {
		if e != nil {
			out = append(out, embedFromDiscordgo(e))
		}
	}
	return out
}
