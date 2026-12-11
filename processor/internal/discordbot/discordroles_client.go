package discordbot

import (
	"errors"
	"fmt"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

// errUnknownID is returned for an ID that is not a valid snowflake. Such an
// ID can't name anything on Discord, so callers treat it as "not found"; no
// request is made.
var errUnknownID = errors.New("discord: not a valid snowflake")

// parseIDs parses every ID, failing with errUnknownID on the first bad one.
func parseIDs(ids ...string) ([]snowflake.ID, error) {
	out := make([]snowflake.ID, len(ids))
	for i, s := range ids {
		id, ok := disgoutil.ParseID(s)
		if !ok {
			return nil, fmt.Errorf("%w: %q", errUnknownID, s)
		}
		out[i] = id
	}
	return out, nil
}

// rolesClient implements discordroles.Client over the disgo REST client.
// GuildIDs still reads the gateway cache through the bot's accessor.
type rolesClient struct {
	b    *Bot
	rest rest.Rest
}

// newRolesClient builds the bot's discordroles.Client on its REST client.
func (b *Bot) newRolesClient() discordroles.Client {
	return &rolesClient{b: b, rest: b.rest}
}

// RolesClient returns the bot's discordroles.Client, or an untyped nil when
// the bot or its REST client is absent.
func (b *Bot) RolesClient() discordroles.Client {
	if b == nil || b.rest == nil {
		return nil
	}
	return b.newRolesClient()
}

func toRoles(in []discord.Role) []discordroles.Role {
	out := make([]discordroles.Role, 0, len(in))
	for _, r := range in {
		out = append(out, discordroles.Role{ID: disgoutil.IDString(r.ID), Name: r.Name})
	}
	return out
}

func toChannel(ch discord.Channel) *discordroles.Channel {
	out := &discordroles.Channel{
		ID:   disgoutil.IDString(ch.ID()),
		Name: ch.Name(),
		Type: discordroles.ChannelType(ch.Type()),
	}
	if gc, ok := ch.(discord.GuildChannel); ok {
		out.GuildID = disgoutil.IDString(gc.GuildID())
		if p := gc.ParentID(); p != nil && *p != 0 {
			out.ParentID = disgoutil.IDString(*p)
		}
	}
	return out
}

func (c *rolesClient) Guild(id string) (*discordroles.Guild, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return nil, err
	}
	g, err := c.rest.GetGuild(ids[0], false)
	if err != nil {
		return nil, err
	}
	return &discordroles.Guild{ID: disgoutil.IDString(g.ID), Name: g.Name, Roles: toRoles(g.Roles)}, nil
}

func (c *rolesClient) GuildRoles(guildID string) ([]discordroles.Role, error) {
	ids, err := parseIDs(guildID)
	if err != nil {
		return nil, err
	}
	roles, err := c.rest.GetRoles(ids[0])
	if err != nil {
		return nil, err
	}
	return toRoles(roles), nil
}

func (c *rolesClient) GuildMember(guildID, userID string) (*discordroles.Member, error) {
	ids, err := parseIDs(guildID, userID)
	if err != nil {
		return nil, err
	}
	m, err := c.rest.GetMember(ids[0], ids[1])
	if err != nil {
		return nil, err
	}
	roles := make([]string, 0, len(m.RoleIDs))
	for _, r := range m.RoleIDs {
		roles = append(roles, disgoutil.IDString(r))
	}
	return &discordroles.Member{Roles: roles}, nil
}

func (c *rolesClient) GuildMemberRoleAdd(guildID, userID, roleID string) error {
	ids, err := parseIDs(guildID, userID, roleID)
	if err != nil {
		return err
	}
	return c.rest.AddMemberRole(ids[0], ids[1], ids[2])
}

func (c *rolesClient) GuildMemberRoleRemove(guildID, userID, roleID string) error {
	ids, err := parseIDs(guildID, userID, roleID)
	if err != nil {
		return err
	}
	return c.rest.RemoveMemberRole(ids[0], ids[1], ids[2])
}

func (c *rolesClient) GuildChannels(guildID string) ([]discordroles.Channel, error) {
	ids, err := parseIDs(guildID)
	if err != nil {
		return nil, err
	}
	chs, err := c.rest.GetGuildChannels(ids[0])
	if err != nil {
		return nil, err
	}
	out := make([]discordroles.Channel, 0, len(chs))
	for _, ch := range chs {
		if ch != nil {
			out = append(out, *toChannel(ch))
		}
	}
	return out, nil
}

func (c *rolesClient) Channel(id string) (*discordroles.Channel, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return nil, err
	}
	ch, err := c.rest.GetChannel(ids[0])
	if err != nil {
		return nil, err
	}
	if ch == nil {
		return nil, fmt.Errorf("discord: channel %s: empty response", id)
	}
	return toChannel(ch), nil
}

func (c *rolesClient) User(id string) (*discordroles.User, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return nil, err
	}
	u, err := c.rest.GetUser(ids[0])
	if err != nil {
		return nil, err
	}
	out := &discordroles.User{ID: disgoutil.IDString(u.ID), Username: u.Username}
	if u.GlobalName != nil {
		out.GlobalName = *u.GlobalName
	}
	return out, nil
}

func (c *rolesClient) GuildIDs() []string {
	return c.b.cachedGuildIDs()
}

// CachedGuildName implements discordroles.GuildNamer from the gateway cache.
func (c *rolesClient) CachedGuildName(id string) (string, bool) {
	return c.b.cachedGuildName(id)
}
