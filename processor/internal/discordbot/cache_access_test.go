package discordbot

import (
	"testing"

	"github.com/bwmarrin/discordgo"
)

func TestCacheAccessors_EmptyBeforeReady(t *testing.T) {
	b := &Bot{session: &discordgo.Session{State: discordgo.NewState()}}

	if got := b.botUserID(); got != "" {
		t.Errorf("botUserID = %q, want empty", got)
	}
	if got := b.botUserName(); got != "" {
		t.Errorf("botUserName = %q, want empty", got)
	}
	if got := b.cachedGuildIDs(); len(got) != 0 {
		t.Errorf("cachedGuildIDs = %v, want empty", got)
	}
	if roles, ok := b.cachedMember("g", "u"); ok || roles != nil {
		t.Errorf("cachedMember = %v, %v, want nil,false", roles, ok)
	}
	if _, ok := b.cachedChannel("c"); ok {
		t.Error("cachedChannel ok = true, want false")
	}
}

func TestCacheAccessors_NilSession(t *testing.T) {
	b := &Bot{}
	if b.botUserID() != "" || b.botUserName() != "" || len(b.cachedGuildIDs()) != 0 {
		t.Error("nil session must yield empty values")
	}
	if _, ok := b.cachedChannel("c"); ok {
		t.Error("cachedChannel ok on nil session")
	}
}

func TestCacheAccessors_Populated(t *testing.T) {
	st := discordgo.NewState()
	st.User = &discordgo.User{ID: "42", Username: "poracle"}
	_ = st.GuildAdd(&discordgo.Guild{ID: "g1"})
	_ = st.ChannelAdd(&discordgo.Channel{ID: "c1", GuildID: "g1", ParentID: "cat", Name: "x", Type: discordgo.ChannelTypeGuildText})
	_ = st.MemberAdd(&discordgo.Member{GuildID: "g1", User: &discordgo.User{ID: "u1"}, Roles: []string{"r1"}})
	b := &Bot{session: &discordgo.Session{State: st}}

	if b.botUserID() != "42" || b.botUserName() != "poracle" {
		t.Errorf("identity = %q/%q", b.botUserID(), b.botUserName())
	}
	if got := b.cachedGuildIDs(); len(got) != 1 || got[0] != "g1" {
		t.Errorf("cachedGuildIDs = %v", got)
	}
	if roles, ok := b.cachedMember("g1", "u1"); !ok || len(roles) != 1 || roles[0] != "r1" {
		t.Errorf("cachedMember = %v, %v", roles, ok)
	}
	ch, ok := b.cachedChannel("c1")
	if !ok || ch.ID != "c1" || ch.ParentID != "cat" || ch.GuildID != "g1" {
		t.Errorf("cachedChannel = %+v, %v", ch, ok)
	}
}
