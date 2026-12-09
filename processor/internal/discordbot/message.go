package discordbot

import (
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

// message is the part of an incoming Discord message the text-command path
// reads. IDs are Poracle's string IDs; GuildID is "" for a DM. It is built
// from a gateway MESSAGE_CREATE by messageFromEvent, or synthesised (no ID)
// when autocreate replays command output into a channel.
type message struct {
	ID        string
	ChannelID string
	GuildID   string
	Content   string
	Author    *messageAuthor
}

// messageAuthor is who wrote a message.
type messageAuthor struct {
	ID       string
	Username string
	Bot      bool
}

// messageFromEvent converts a disgo MESSAGE_CREATE. It returns nil for a nil
// event.
func messageFromEvent(e *events.MessageCreate) *message {
	if e == nil || e.GenericMessage == nil {
		return nil
	}
	m := &message{
		ID:        idOrEmpty(e.Message.ID),
		ChannelID: idOrEmpty(e.ChannelID),
		Content:   e.Message.Content,
		Author: &messageAuthor{
			ID:       idOrEmpty(e.Message.Author.ID),
			Username: e.Message.Author.Username,
			Bot:      e.Message.Author.Bot,
		},
	}
	if e.GuildID != nil {
		m.GuildID = idOrEmpty(*e.GuildID)
	}
	return m
}

// idOrEmpty renders a snowflake as a string, "" for the zero ID (a field the
// payload did not carry).
func idOrEmpty(id snowflake.ID) string {
	if id == 0 {
		return ""
	}
	return disgoutil.IDString(id)
}
