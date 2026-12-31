package discordbot

import (
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
)

// rolesRESTStub embeds rest.Rest as a nil interface: any method it does not
// override panics, which proves the adapter never reached REST.
type rolesRESTStub struct {
	rest.Rest
	t       *testing.T
	members map[[2]snowflake.ID]*discord.Member
	calls   int
}

func (s *rolesRESTStub) GetMember(guildID, userID snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	s.calls++
	if guildID == 0 || userID == 0 {
		s.t.Fatalf("GetMember called with a zero ID (%d, %d)", guildID, userID)
	}
	m, ok := s.members[[2]snowflake.ID{guildID, userID}]
	if !ok {
		return nil, &rest.Error{Code: 10007}
	}
	return m, nil
}

func TestRolesClient_InvalidIDNotFound(t *testing.T) {
	stub := &rolesRESTStub{t: t}
	c := (&Bot{rest: stub}).RolesClient()
	if c == nil {
		t.Fatal("RolesClient returned nil with a REST client present")
	}

	if m, err := c.GuildMember("guild", "not-a-snowflake"); err == nil || m != nil {
		t.Errorf("GuildMember(invalid) = %v, %v; want nil, error", m, err)
	}
	if m, err := c.GuildMember("123", "0"); err == nil || m != nil {
		t.Errorf("GuildMember(zero user) = %v, %v; want nil, error", m, err)
	}
	if g, err := c.Guild(""); err == nil || g != nil {
		t.Errorf("Guild(\"\") = %v, %v; want nil, error", g, err)
	}
	if r, err := c.GuildRoles("x"); err == nil || r != nil {
		t.Errorf("GuildRoles(invalid) = %v, %v; want nil, error", r, err)
	}
	if err := c.GuildMemberRoleAdd("1", "2", "nope"); err == nil {
		t.Error("GuildMemberRoleAdd(invalid role) = nil, want error")
	}
	if err := c.GuildMemberRoleRemove("nope", "2", "3"); err == nil {
		t.Error("GuildMemberRoleRemove(invalid guild) = nil, want error")
	}
	if ch, err := c.GuildChannels("-1"); err == nil || ch != nil {
		t.Errorf("GuildChannels(invalid) = %v, %v; want nil, error", ch, err)
	}
	if ch, err := c.Channel("abc"); err == nil || ch != nil {
		t.Errorf("Channel(invalid) = %v, %v; want nil, error", ch, err)
	}
	if u, err := c.User("99999999999999999999999"); err == nil || u != nil {
		t.Errorf("User(overflow) = %v, %v; want nil, error", u, err)
	}
	if stub.calls != 0 {
		t.Errorf("REST called %d times for invalid IDs", stub.calls)
	}
}

func TestRolesClient_GuildMemberMapsRoles(t *testing.T) {
	stub := &rolesRESTStub{t: t, members: map[[2]snowflake.ID]*discord.Member{
		{100, 200}: {RoleIDs: []snowflake.ID{300, 400}},
	}}
	c := (&Bot{rest: stub}).RolesClient()
	if c == nil {
		t.Fatal("RolesClient returned nil with a REST client present")
	}

	m, err := c.GuildMember("100", "200")
	if err != nil {
		t.Fatalf("GuildMember: %v", err)
	}
	if len(m.Roles) != 2 || m.Roles[0] != "300" || m.Roles[1] != "400" {
		t.Errorf("roles = %v, want [300 400]", m.Roles)
	}
	if _, err := c.GuildMember("100", "201"); err == nil {
		t.Error("GuildMember(unknown) = nil error, want REST error")
	}
}
