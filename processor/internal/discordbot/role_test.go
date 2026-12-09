package discordbot

import (
	"fmt"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/config"
)

// roleRESTStub serves one guild and member and records role changes on top
// of the messaging stub. Other REST calls panic on the nil embedded interface.
type roleRESTStub struct {
	messagingRESTStub
	memberRoles []snowflake.ID
	added       []string // guild/user/role
	removed     []string
}

func (s *roleRESTStub) GetGuild(guildID snowflake.ID, _ bool, _ ...rest.RequestOpt) (*discord.RestGuild, error) {
	return &discord.RestGuild{Guild: discord.Guild{ID: guildID, Name: "G"}}, nil
}

func (s *roleRESTStub) GetMember(guildID, userID snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	return &discord.Member{GuildID: guildID, RoleIDs: s.memberRoles}, nil
}

func (s *roleRESTStub) AddMemberRole(guildID, userID, roleID snowflake.ID, _ ...rest.RequestOpt) error {
	s.added = append(s.added, fmt.Sprintf("%d/%d/%d", guildID, userID, roleID))
	return nil
}

func (s *roleRESTStub) RemoveMemberRole(guildID, userID, roleID snowflake.ID, _ ...rest.RequestOpt) error {
	s.removed = append(s.removed, fmt.Sprintf("%d/%d/%d", guildID, userID, roleID))
	return nil
}

type fmtTranslator struct{}

func (fmtTranslator) T(k string) string            { return k }
func (fmtTranslator) Tf(k string, a ...any) string { return k + fmt.Sprint(a...) }

func TestRoleToggle_ExclusiveSetSwapsRoles(t *testing.T) {
	stub := &roleRESTStub{memberRoles: []snowflake.ID{71}}
	b := &Bot{rest: stub}
	subs := map[string]config.RoleSubscriptionEntry{
		"333": {ExclusiveRoles: []map[string]string{{"red": "71", "blue": "72"}}},
	}

	b.handleRoleToggle(guildMessage("111", "222", "", "444"), "444", []string{"blue"}, subs, fmtTranslator{}, true)

	if len(stub.added) != 1 || stub.added[0] != "333/444/72" {
		t.Errorf("added = %v", stub.added)
	}
	if len(stub.removed) != 1 || stub.removed[0] != "333/444/71" {
		t.Errorf("removed = %v", stub.removed)
	}
	if len(stub.sent) != 2 {
		t.Errorf("sent = %+v", stub.sent)
	}
}

func TestRoleToggle_InvalidGuildSkipped(t *testing.T) {
	stub := &roleRESTStub{}
	b := &Bot{rest: stub}
	subs := map[string]config.RoleSubscriptionEntry{"not-a-guild": {Roles: map[string]string{"red": "71"}}}

	b.handleRoleToggle(guildMessage("111", "222", "", "444"), "444", []string{"red"}, subs, fmtTranslator{}, true)

	if len(stub.added) != 0 {
		t.Errorf("added = %v", stub.added)
	}
	// The guild is skipped like a failed fetch, so the role is reported unknown.
	if len(stub.sent) != 1 || stub.sent[0].msg.Content != "msg.role.unknownred" {
		t.Errorf("sent = %+v", stub.sent)
	}
}
