package discordbot

import (
	"github.com/bwmarrin/discordgo"

	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

// rolesClient implements discordroles.Client over a discordgo session.
type rolesClient struct{ s *discordgo.Session }

// NewRolesClient wraps a discordgo session as a discordroles.Client.
func NewRolesClient(s *discordgo.Session) discordroles.Client { return &rolesClient{s: s} }

// RolesClient returns the bot's discordroles.Client, or an untyped nil when
// the bot or its session is absent.
func (b *Bot) RolesClient() discordroles.Client {
	if b == nil || b.session == nil {
		return nil
	}
	return NewRolesClient(b.session)
}

func toRoles(in []*discordgo.Role) []discordroles.Role {
	out := make([]discordroles.Role, 0, len(in))
	for _, r := range in {
		if r != nil {
			out = append(out, discordroles.Role{ID: r.ID, Name: r.Name})
		}
	}
	return out
}

func toChannel(ch *discordgo.Channel) *discordroles.Channel {
	return &discordroles.Channel{
		ID: ch.ID, Name: ch.Name, GuildID: ch.GuildID, ParentID: ch.ParentID,
		Type: discordroles.ChannelType(ch.Type),
	}
}

func (c *rolesClient) Guild(id string) (*discordroles.Guild, error) {
	g, err := c.s.Guild(id)
	if err != nil {
		return nil, err
	}
	return &discordroles.Guild{ID: g.ID, Name: g.Name, Roles: toRoles(g.Roles)}, nil
}

func (c *rolesClient) GuildRoles(guildID string) ([]discordroles.Role, error) {
	roles, err := c.s.GuildRoles(guildID)
	if err != nil {
		return nil, err
	}
	return toRoles(roles), nil
}

func (c *rolesClient) GuildMember(guildID, userID string) (*discordroles.Member, error) {
	m, err := c.s.GuildMember(guildID, userID)
	if err != nil {
		return nil, err
	}
	return &discordroles.Member{Roles: m.Roles}, nil
}

func (c *rolesClient) GuildMemberRoleAdd(guildID, userID, roleID string) error {
	return c.s.GuildMemberRoleAdd(guildID, userID, roleID)
}

func (c *rolesClient) GuildMemberRoleRemove(guildID, userID, roleID string) error {
	return c.s.GuildMemberRoleRemove(guildID, userID, roleID)
}

func (c *rolesClient) GuildChannels(guildID string) ([]discordroles.Channel, error) {
	chs, err := c.s.GuildChannels(guildID)
	if err != nil {
		return nil, err
	}
	out := make([]discordroles.Channel, 0, len(chs))
	for _, ch := range chs {
		out = append(out, *toChannel(ch))
	}
	return out, nil
}

func (c *rolesClient) Channel(id string) (*discordroles.Channel, error) {
	ch, err := c.s.Channel(id)
	if err != nil {
		return nil, err
	}
	return toChannel(ch), nil
}

func (c *rolesClient) User(id string) (*discordroles.User, error) {
	u, err := c.s.User(id)
	if err != nil {
		return nil, err
	}
	return &discordroles.User{ID: u.ID, Username: u.Username, GlobalName: u.GlobalName}, nil
}

func (c *rolesClient) GuildIDs() []string {
	if c.s.State == nil {
		return nil
	}
	ids := make([]string, 0, len(c.s.State.Guilds))
	for _, g := range c.s.State.Guilds {
		ids = append(ids, g.ID)
	}
	return ids
}
