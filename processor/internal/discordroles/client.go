package discordroles

// ChannelType mirrors Discord's numeric channel type values.
type ChannelType int

// Discord channel types used by Poracle.
const (
	ChannelText          ChannelType = 0
	ChannelVoice         ChannelType = 2
	ChannelCategory      ChannelType = 4
	ChannelNews          ChannelType = 5
	ChannelNewsThread    ChannelType = 10
	ChannelPublicThread  ChannelType = 11
	ChannelPrivateThread ChannelType = 12
	ChannelStageVoice    ChannelType = 13
	ChannelForum         ChannelType = 15
)

// Role is a guild role.
type Role struct{ ID, Name string }

// Guild is a guild with its roles.
type Guild struct {
	ID, Name string
	Roles    []Role
}

// Member is a guild member's role membership (@everyone omitted).
type Member struct{ Roles []string }

// Channel is a guild channel or thread.
type Channel struct {
	ID, Name, GuildID, ParentID string
	Type                        ChannelType
}

// User is a Discord user.
type User struct{ ID, Username, GlobalName string }

// Client is the Discord REST/state surface needed outside the bot package.
// Implementations live in internal/discordbot.
type Client interface {
	Guild(id string) (*Guild, error)
	GuildRoles(guildID string) ([]Role, error)
	GuildMember(guildID, userID string) (*Member, error)
	GuildMemberRoleAdd(guildID, userID, roleID string) error
	GuildMemberRoleRemove(guildID, userID, roleID string) error
	GuildChannels(guildID string) ([]Channel, error)
	Channel(id string) (*Channel, error)
	User(id string) (*User, error)
	// GuildIDs returns the guilds the gateway knows about.
	GuildIDs() []string
}

// GuildNamer is an optional Client extension: a guild name from the gateway
// cache, with no request.
type GuildNamer interface {
	CachedGuildName(id string) (string, bool)
}

// GuildName returns a guild's name, from the gateway cache when c offers one
// and the guild is cached, otherwise from c.Guild.
func GuildName(c Client, id string) (string, error) {
	if n, ok := c.(GuildNamer); ok {
		if name, ok := n.CachedGuildName(id); ok {
			return name, nil
		}
	}
	g, err := c.Guild(id)
	if err != nil {
		return "", err
	}
	return g.Name, nil
}
