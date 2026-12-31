package discordbot

import (
	"github.com/disgoorg/disgo/events"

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

	// MemberRoles are the author's guild role IDs as the MESSAGE_CREATE
	// carried them, when HasMember is set (a guild message from a user; not
	// a DM, a webhook or a synthesised message).
	MemberRoles []string
	HasMember   bool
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
		ID:        disgoutil.IDOrEmpty(e.Message.ID),
		ChannelID: disgoutil.IDOrEmpty(e.ChannelID),
		Content:   e.Message.Content,
		Author: &messageAuthor{
			ID:       disgoutil.IDOrEmpty(e.Message.Author.ID),
			Username: e.Message.Author.Username,
			Bot:      e.Message.Author.Bot,
		},
	}
	if e.GuildID != nil {
		m.GuildID = disgoutil.IDOrEmpty(*e.GuildID)
		if mem := e.Message.Member; mem != nil {
			m.HasMember = true
			for _, r := range mem.RoleIDs {
				m.MemberRoles = append(m.MemberRoles, disgoutil.IDString(r))
			}
		}
	}
	return m
}
