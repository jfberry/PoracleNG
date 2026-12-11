package discordbot

import (
	"fmt"
	"strings"

	"github.com/disgoorg/disgo/discord"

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
