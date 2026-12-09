package discordbot

import (
	"github.com/bwmarrin/discordgo"

	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

// Every read of the gateway cache goes through these accessors so the cache
// backend can change without touching the rest of the bot. They are safe
// before READY and with no session: identity is "" and lookups miss.

// botUserID is the bot's own user ID, "" until the gateway READY lands.
func (b *Bot) botUserID() string {
	if b == nil || b.session == nil || b.session.State == nil {
		return ""
	}
	st := b.session.State
	st.RLock()
	defer st.RUnlock()
	if st.User == nil {
		return ""
	}
	return st.User.ID
}

// botUserName is the bot's own username, "" until READY.
func (b *Bot) botUserName() string {
	if b == nil || b.session == nil || b.session.State == nil {
		return ""
	}
	st := b.session.State
	st.RLock()
	defer st.RUnlock()
	if st.User == nil {
		return ""
	}
	return st.User.Username
}

// cachedGuildIDs lists the guilds the gateway has told us about.
func (b *Bot) cachedGuildIDs() []string {
	if b == nil || b.session == nil || b.session.State == nil {
		return nil
	}
	st := b.session.State
	st.RLock()
	defer st.RUnlock()
	ids := make([]string, 0, len(st.Guilds))
	for _, g := range st.Guilds {
		ids = append(ids, g.ID)
	}
	return ids
}

// cachedMember returns the role IDs of a cached guild member.
func (b *Bot) cachedMember(guildID, userID string) ([]string, bool) {
	if b == nil || b.session == nil || b.session.State == nil {
		return nil, false
	}
	m, err := b.session.State.Member(guildID, userID)
	if err != nil || m == nil {
		return nil, false
	}
	return m.Roles, true
}

// cachedChannel returns a cached channel, or false on a miss.
func (b *Bot) cachedChannel(id string) (discordroles.Channel, bool) {
	if b == nil || b.session == nil || b.session.State == nil {
		return discordroles.Channel{}, false
	}
	ch, err := b.session.State.Channel(id)
	if err != nil || ch == nil {
		return discordroles.Channel{}, false
	}
	return gatewayChannel(ch), true
}

// gatewayChannel converts a discordgo cache channel; it goes away when the
// cache moves to disgo.
func gatewayChannel(ch *discordgo.Channel) discordroles.Channel {
	return discordroles.Channel{
		ID: ch.ID, Name: ch.Name, GuildID: ch.GuildID, ParentID: ch.ParentID,
		Type: discordroles.ChannelType(ch.Type),
	}
}
