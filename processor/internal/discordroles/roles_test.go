package discordroles

import (
	"slices"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/config"
)

func TestMemberRoleIDsAppendsEveryone(t *testing.T) {
	roles := []string{"r1", "r2"}
	got := MemberRoleIDs("guild-1", roles)
	if want := []string{"r1", "r2", "guild-1"}; !slices.Equal(got, want) {
		t.Errorf("MemberRoleIDs=%v, want %v", got, want)
	}
	if want := []string{"r1", "r2"}; !slices.Equal(roles, want) {
		t.Errorf("input mutated to %v", roles)
	}
}

func TestMemberRoleIDsNoRoles(t *testing.T) {
	// A member with no explicit roles still holds @everyone.
	if got := MemberRoleIDs("guild-1", nil); !slices.Equal(got, []string{"guild-1"}) {
		t.Errorf("MemberRoleIDs(nil)=%v, want [guild-1]", got)
	}
}

type fakeClient struct {
	Client
	memberRoles map[string][]string
	added       []string
	removed     []string
	channels    []Channel
}

func (f *fakeClient) GuildMember(_, userID string) (*Member, error) {
	return &Member{Roles: f.memberRoles[userID]}, nil
}

func (f *fakeClient) GuildMemberRoleAdd(_, _, roleID string) error {
	f.added = append(f.added, roleID)
	return nil
}

func (f *fakeClient) GuildMemberRoleRemove(_, _, roleID string) error {
	f.removed = append(f.removed, roleID)
	return nil
}

func (f *fakeClient) GuildChannels(string) ([]Channel, error) { return f.channels, nil }

func TestSetUserRole_AddsAndRemovesExclusive(t *testing.T) {
	f := &fakeClient{memberRoles: map[string][]string{"u": {"red"}}}
	subs := map[string]config.RoleSubscriptionEntry{
		"g": {ExclusiveRoles: []map[string]string{{"Red": "red", "Blue": "blue"}}},
	}
	changes, err := SetUserRole(f, subs, "u", "blue", true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.added, []string{"blue"}) || !slices.Equal(f.removed, []string{"red"}) {
		t.Errorf("added=%v removed=%v", f.added, f.removed)
	}
	if len(changes) != 2 {
		t.Errorf("changes=%v", changes)
	}
}

func TestGetAllChannelIDs_FiltersTypes(t *testing.T) {
	f := &fakeClient{channels: []Channel{
		{ID: "text", Type: ChannelText}, {ID: "voice", Type: ChannelVoice},
		{ID: "cat", Type: ChannelCategory}, {ID: "news", Type: ChannelNews},
		{ID: "nt", Type: ChannelNewsThread}, {ID: "pt", Type: ChannelPublicThread},
		{ID: "prt", Type: ChannelPrivateThread}, {ID: "stage", Type: ChannelStageVoice},
		{ID: "forum", Type: ChannelForum},
	}}
	got, err := GetAllChannelIDs(f, []string{"g"})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got["g"] {
		ids = append(ids, c.ID)
	}
	if want := []string{"text", "news", "nt", "pt", "prt", "forum"}; !slices.Equal(ids, want) {
		t.Errorf("ids=%v want %v", ids, want)
	}
}

type namerClient struct {
	Client
	cached map[string]string
	calls  int
}

func (n *namerClient) CachedGuildName(id string) (string, bool) {
	name, ok := n.cached[id]
	return name, ok
}

func (n *namerClient) Guild(id string) (*Guild, error) {
	n.calls++
	return &Guild{ID: id, Name: "rest-" + id}, nil
}

func TestGuildName_PrefersCache(t *testing.T) {
	c := &namerClient{cached: map[string]string{"1": "cached"}}
	if name, err := GuildName(c, "1"); err != nil || name != "cached" || c.calls != 0 {
		t.Errorf("cached guild: %q, %v, %d REST calls", name, err, c.calls)
	}
	if name, err := GuildName(c, "2"); err != nil || name != "rest-2" || c.calls != 1 {
		t.Errorf("uncached guild: %q, %v, %d REST calls", name, err, c.calls)
	}
}
