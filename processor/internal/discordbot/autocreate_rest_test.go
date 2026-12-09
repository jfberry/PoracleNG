package discordbot

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// autocreateRESTStub records the REST calls the autocreate paths make. Any
// call it does not implement panics on the nil embedded interface (via the
// messaging stub).
type autocreateRESTStub struct {
	messagingRESTStub

	nextID snowflake.ID

	channelCreates []discord.GuildChannelCreate
	createGuild    []snowflake.ID
	roleCreates    []discord.RoleCreate
	threadCreates  []discord.ThreadCreate
	threadParents  []snowflake.ID
	updates        []sentUpdate
	updateErr      error
	pins           []string
	deletedMsgs    []string
	deletedChans   []snowflake.ID
	deletedHooks   []snowflake.ID
	webhooks       []discord.Webhook

	guildChannels []discord.GuildChannel
	activeThreads []discord.GuildThread
	roles         []discord.Role
	guildCalls    int

	threadMember   *discord.ThreadMember
	threadMemberIn []string
	threadAdds     []string
}

type sentUpdate struct {
	channel, message snowflake.ID
	update           discord.MessageUpdate
}

func (s *autocreateRESTStub) id() snowflake.ID {
	if s.nextID == 0 {
		s.nextID = 5000
	}
	s.nextID++
	return s.nextID
}

func (s *autocreateRESTStub) CreateGuildChannel(guildID snowflake.ID, c discord.GuildChannelCreate, _ ...rest.RequestOpt) (discord.GuildChannel, error) {
	s.createGuild = append(s.createGuild, guildID)
	s.channelCreates = append(s.channelCreates, c)
	raw, _ := json.Marshal(map[string]any{"id": s.id().String(), "type": int(c.Type()), "guild_id": guildID.String(), "name": "x"})
	var ch discord.UnmarshalChannel
	if err := json.Unmarshal(raw, &ch); err != nil {
		return nil, err
	}
	return ch.Channel.(discord.GuildChannel), nil
}

func (s *autocreateRESTStub) CreateRole(_ snowflake.ID, rc discord.RoleCreate, _ ...rest.RequestOpt) (*discord.Role, error) {
	s.roleCreates = append(s.roleCreates, rc)
	return &discord.Role{ID: 901, Name: rc.Name}, nil
}

func (s *autocreateRESTStub) CreateThread(channelID snowflake.ID, tc discord.ThreadCreate, _ ...rest.RequestOpt) (*discord.GuildThread, error) {
	s.threadParents = append(s.threadParents, channelID)
	s.threadCreates = append(s.threadCreates, tc)
	th := guildThread(nil, s.id().String(), channelID.String(), "")
	return &th, nil
}

func (s *autocreateRESTStub) UpdateMessage(channelID, messageID snowflake.ID, mu discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	s.updates = append(s.updates, sentUpdate{channelID, messageID, mu})
	if s.updateErr != nil {
		return nil, s.updateErr
	}
	return &discord.Message{ID: messageID, ChannelID: channelID}, nil
}

func (s *autocreateRESTStub) PinMessage(channelID, messageID snowflake.ID, _ ...rest.RequestOpt) error {
	s.pins = append(s.pins, channelID.String()+"/"+messageID.String())
	return nil
}

func (s *autocreateRESTStub) DeleteMessage(channelID, messageID snowflake.ID, _ ...rest.RequestOpt) error {
	s.deletedMsgs = append(s.deletedMsgs, channelID.String()+"/"+messageID.String())
	return nil
}

func (s *autocreateRESTStub) DeleteChannel(channelID snowflake.ID, _ ...rest.RequestOpt) error {
	s.deletedChans = append(s.deletedChans, channelID)
	return nil
}

func (s *autocreateRESTStub) GetWebhooks(snowflake.ID, ...rest.RequestOpt) ([]discord.Webhook, error) {
	return s.webhooks, nil
}

func (s *autocreateRESTStub) DeleteWebhook(id snowflake.ID, _ ...rest.RequestOpt) error {
	s.deletedHooks = append(s.deletedHooks, id)
	return nil
}

func (s *autocreateRESTStub) GetGuildChannels(snowflake.ID, ...rest.RequestOpt) ([]discord.GuildChannel, error) {
	s.guildCalls++
	return s.guildChannels, nil
}

func (s *autocreateRESTStub) GetActiveGuildThreads(snowflake.ID, ...rest.RequestOpt) (*discord.GuildActiveThreads, error) {
	return &discord.GuildActiveThreads{Threads: s.activeThreads}, nil
}

func (s *autocreateRESTStub) GetRoles(snowflake.ID, ...rest.RequestOpt) ([]discord.Role, error) {
	return s.roles, nil
}

func (s *autocreateRESTStub) GetThreadMember(threadID, userID snowflake.ID, withMember bool, _ ...rest.RequestOpt) (*discord.ThreadMember, error) {
	s.threadMemberIn = append(s.threadMemberIn, threadID.String()+"/"+userID.String())
	if withMember {
		return nil, errors.New("with_member must be false")
	}
	if s.threadMember == nil {
		return nil, &rest.Error{Code: 10003}
	}
	return s.threadMember, nil
}

func (s *autocreateRESTStub) AddThreadMember(threadID, userID snowflake.ID, _ ...rest.RequestOpt) error {
	s.threadAdds = append(s.threadAdds, threadID.String()+"/"+userID.String())
	return nil
}

// guildThread builds a disgo GuildThread from JSON (its fields are private).
func guildThread(t *testing.T, id, parentID, archiveTS string) discord.GuildThread {
	meta := map[string]any{"archived": archiveTS != "", "auto_archive_duration": 10080, "locked": false}
	if archiveTS != "" {
		meta["archive_timestamp"] = archiveTS
	}
	raw, _ := json.Marshal(map[string]any{
		"id": id, "type": 12, "guild_id": "333", "parent_id": parentID, "name": "th",
		"thread_metadata": meta,
	})
	var th discord.GuildThread
	if err := json.Unmarshal(raw, &th); err != nil {
		if t != nil {
			t.Fatal(err)
		}
		panic(err)
	}
	return th
}

// jsonMap marshals v and decodes it back into a generic map, so two
// payloads can be compared field by field regardless of key order.
func jsonMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func assertSameJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	g, w := jsonMap(t, got), jsonMap(t, want)
	if !reflect.DeepEqual(g, w) {
		gj, _ := json.Marshal(g)
		wj, _ := json.Marshal(w)
		t.Errorf("%s body differs from discordgo:\n got  %s\n want %s", what, gj, wj)
	}
}

func boolp(v bool) *bool { return &v }

// TestApplyAutocreate_ChannelCreateBodiesMatchDiscordgo runs a live (not
// dry-run) autocreate for a category with a role overwrite, a text channel
// with topic and a role overwrite on a role that has to be created, and a
// voice channel, and checks every create body against what discordgo's
// GuildChannelCreateData marshalled to.
func TestApplyAutocreate_ChannelCreateBodiesMatchDiscordgo(t *testing.T) {
	stub := &autocreateRESTStub{}
	b := &Bot{rest: stub}
	snap := newTestSnapshot()
	snap.addRole("900", "Admins")

	tmpl := &channelTemplate{
		Name: "city",
		Definition: channelDefinition{
			Category: &categoryDefinition{
				CategoryName: "{0}",
				Roles:        []roleEntry{{Name: "Admins", View: boolp(true), Send: boolp(false), Threads: boolp(true)}},
			},
			Channels: []channelEntry{
				{
					ChannelName: "{0}-alerts", Topic: "Alerts for {0}",
					Roles: []roleEntry{{Name: "{0} members", View: boolp(true), ViewHistory: boolp(true), PingEveryone: boolp(false), Events: boolp(true)}},
				},
				{ChannelName: "{0}-voice", ChannelType: "voice"},
			},
		},
	}
	rep := &collectingReporter{}
	result := b.applyAutocreate(&autocreateActor{UserID: "1"}, snap, tmpl, []string{"gent"}, []string{"Gent"}, "333", rep, applyAutocreateOptions{})
	if len(result.Errors) > 0 {
		t.Fatalf("errors: %v (reporter %v)", result.Errors, rep.errors)
	}
	if len(stub.channelCreates) != 3 {
		t.Fatalf("channel creates = %d, want 3", len(stub.channelCreates))
	}
	for i, g := range stub.createGuild {
		if g != 333 {
			t.Errorf("create %d guild = %d, want 333", i, g)
		}
	}
	if len(stub.roleCreates) != 1 || stub.roleCreates[0].Name != "Gent members" {
		t.Fatalf("role creates = %+v, want one named \"Gent members\"", stub.roleCreates)
	}
	if got := snap.findRole("gent members"); got != "901" {
		t.Errorf("snapshot role = %q, want 901", got)
	}

	catID := result.CategoryID
	if catID != "5001" {
		t.Fatalf("category id = %q, want 5001", catID)
	}
	assertSameJSON(t, "category", stub.channelCreates[0], discordgo.GuildChannelCreateData{
		Name: "Gent",
		Type: discordgo.ChannelTypeGuildCategory,
		PermissionOverwrites: []*discordgo.PermissionOverwrite{{
			ID: "900", Type: discordgo.PermissionOverwriteTypeRole,
			Allow: discordgo.PermissionViewChannel | discordgo.PermissionManageThreads,
			Deny:  discordgo.PermissionSendMessages,
		}},
	})
	assertSameJSON(t, "text channel", stub.channelCreates[1], discordgo.GuildChannelCreateData{
		Name:     "Gent-alerts",
		Type:     discordgo.ChannelTypeGuildText,
		Topic:    "Alerts for Gent",
		ParentID: catID,
		PermissionOverwrites: []*discordgo.PermissionOverwrite{{
			ID: "901", Type: discordgo.PermissionOverwriteTypeRole,
			Allow: discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory | 0x0000002000000000,
			Deny:  discordgo.PermissionMentionEveryone,
		}},
	})
	// A voice channel's topic is deliberately not sent (disgo's voice create
	// has no topic field; Discord ignores topic on voice channels).
	assertSameJSON(t, "voice channel", stub.channelCreates[2], discordgo.GuildChannelCreateData{
		Name:     "Gent-voice",
		Type:     discordgo.ChannelTypeGuildVoice,
		ParentID: catID,
	})
	if result.ChannelIDs["Gent-alerts"] != "5002" || result.ChannelIDs["Gent-voice"] != "5003" {
		t.Errorf("channel ids = %v", result.ChannelIDs)
	}
	if result.MasterChannelID != "5002" {
		t.Errorf("master = %q, want 5002", result.MasterChannelID)
	}
}

// TestCreateRoleBody pins the role-create JSON. discordgo sent only
// {"name":…}; disgo also sends a default colors object (RoleColors is a
// struct, so omitempty keeps it). A disgo upgrade that changes the body
// fails here.
func TestCreateRoleBody(t *testing.T) {
	stub := &autocreateRESTStub{}
	b := &Bot{rest: stub}
	id, err := b.createRole("333", "Gent members")
	if err != nil || id != "901" {
		t.Fatalf("createRole = %q, %v; want 901", id, err)
	}
	if len(stub.roleCreates) != 1 {
		t.Fatalf("role creates = %d, want 1", len(stub.roleCreates))
	}
	raw, err := json.Marshal(stub.roleCreates[0])
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"name":"Gent members","colors":{"primary_color":0,"secondary_color":null,"tertiary_color":null}}`
	if string(raw) != want {
		t.Errorf("role create body = %s, want %s", raw, want)
	}
	if _, err := b.createRole("bad", "x"); err == nil || len(stub.roleCreates) != 1 {
		t.Errorf("invalid guild: err=%v creates=%d, want an error and no request", err, len(stub.roleCreates))
	}
}

// TestChannelCreateBody_MemberOverwriteMatchesDiscordgo pins the member
// overwrite shape: autocreate only builds role overwrites today, but a
// member overwrite in a create body must marshal as discordgo's did.
func TestChannelCreateBody_MemberOverwriteMatchesDiscordgo(t *testing.T) {
	allow, deny := computePermissions(roleEntry{Send: boolp(true), Webhooks: boolp(false)})
	got := discord.GuildTextChannelCreate{
		Name:     "solo",
		ParentID: 42,
		PermissionOverwrites: []discord.PermissionOverwrite{discord.MemberPermissionOverwrite{
			UserID: 777, Allow: discord.Permissions(allow), Deny: discord.Permissions(deny),
		}},
	}
	assertSameJSON(t, "member overwrite channel", got, discordgo.GuildChannelCreateData{
		Name:     "solo",
		Type:     discordgo.ChannelTypeGuildText,
		ParentID: "42",
		PermissionOverwrites: []*discordgo.PermissionOverwrite{{
			ID: "777", Type: discordgo.PermissionOverwriteTypeMember,
			Allow: discordgo.PermissionSendMessages, Deny: discordgo.PermissionManageWebhooks,
		}},
	})
}

// TestApplyAutocreate_InvalidGuildCreatesNothing: a guild ID that isn't a
// snowflake fails the category create without a request (the existing
// create-failure path).
func TestApplyAutocreate_InvalidGuildCreatesNothing(t *testing.T) {
	stub := &autocreateRESTStub{}
	b := &Bot{rest: stub}
	tmpl := &channelTemplate{Definition: channelDefinition{
		Category: &categoryDefinition{CategoryName: "C"},
		Channels: []channelEntry{{ChannelName: "c"}},
	}}
	rep := &collectingReporter{}
	result := b.applyAutocreate(&autocreateActor{}, newTestSnapshot(), tmpl, nil, nil, "not-a-guild", rep, applyAutocreateOptions{})
	if len(stub.channelCreates) != 0 {
		t.Errorf("channel creates = %d, want 0", len(stub.channelCreates))
	}
	if result.CategoryID != "" || len(result.Errors) != 1 || len(rep.errors) != 1 {
		t.Errorf("result = %+v, reporter errors %v; want one create failure", result, rep.errors)
	}
}

// TestCreateThreadsForChannel_PrivateThreadBody checks the thread create
// against discordgo's ThreadStart body.
func TestCreateThreadsForChannel_PrivateThreadBody(t *testing.T) {
	stub := &autocreateRESTStub{}
	humans := store.NewMockHumanStore()
	b := &Bot{rest: stub, threadCache: newThreadCache(filepath.Join(t.TempDir(), "threads.json"))}
	b.Humans = humans

	chDef := channelEntry{Threads: []threadEntry{{Name: "Hundo {0}"}}}
	entries := b.createThreadsForChannel(&autocreateActor{}, &collectingReporter{}, "333", "222", chDef, []string{"gent"}, applyAutocreateOptions{}, &applyAutocreateResult{})
	if len(stub.threadCreates) != 1 || stub.threadParents[0] != 222 {
		t.Fatalf("thread creates = %d in %v, want 1 in 222", len(stub.threadCreates), stub.threadParents)
	}
	assertSameJSON(t, "thread", stub.threadCreates[0], discordgo.ThreadStart{
		Name:                "Hundo gent",
		Type:                discordgo.ChannelTypeGuildPrivateThread,
		AutoArchiveDuration: 10080,
		Invitable:           false,
	})
	if len(entries) != 1 || entries[0].ThreadID != "5001" {
		t.Fatalf("entries = %+v, want thread 5001", entries)
	}
	if h, _ := humans.Get("5001"); h == nil || h.Type != bot.TypeDiscordThread || h.Name != "Hundo gent" {
		t.Errorf("thread human = %+v", h)
	}
}

func buttonsByCustomID(t *testing.T, comps any) map[string]map[string]any {
	t.Helper()
	raw, err := json.Marshal(comps)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Type       int              `json:"type"`
		Components []map[string]any `json:"components"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, r := range rows {
		if r.Type != 1 {
			t.Errorf("row type = %d, want 1 (action row)", r.Type)
		}
		for _, c := range r.Components {
			out[c["custom_id"].(string)] = c
		}
	}
	return out
}

// TestEmitPickerPost_ComponentsAndPin posts a fresh picker and checks the
// buttons (custom_id, label, style, type) against what discordgo sent, then
// the pin of the first message.
func TestEmitPickerPost_ComponentsAndPin(t *testing.T) {
	stub := &autocreateRESTStub{}
	b := &Bot{rest: stub, threadCache: newThreadCache(filepath.Join(t.TempDir(), "threads.json"))}
	entries := []threadCacheEntry{
		{ThreadID: "601", Label: "Hundo", Style: "primary"},
		{ThreadID: "602", Label: "Nundo"},
	}
	picker := &threadPickerDef{EmbedTitle: "Join {0}", EmbedDescription: "Pick one", Pinned: true}
	b.emitPickerPost(&collectingReporter{}, "222", picker, entries, []string{"gent"}, applyAutocreateOptions{}, &applyAutocreateResult{})

	if len(stub.sent) != 1 || stub.sent[0].channel != 222 {
		t.Fatalf("sent = %+v, want one message to 222", stub.sent)
	}
	msg := stub.sent[0].msg
	if len(msg.Embeds) != 1 || msg.Embeds[0].Title != "Join gent" || msg.Embeds[0].Description != "Pick one" {
		t.Errorf("embeds = %+v", msg.Embeds)
	}
	got := buttonsByCustomID(t, msg.Components)
	want := buttonsByCustomID(t, []discordgo.MessageComponent{discordgo.ActionsRow{Components: []discordgo.MessageComponent{
		discordgo.Button{Label: "Hundo", Style: discordgo.PrimaryButton, CustomID: "poracle:thread:222:601:join"},
		discordgo.Button{Label: "Nundo", Style: discordgo.SecondaryButton, CustomID: "poracle:thread:222:602:join"},
	}}})
	if len(got) != len(want) {
		t.Fatalf("buttons = %v, want %v", got, want)
	}
	for id, w := range want {
		g, ok := got[id]
		if !ok {
			t.Errorf("missing button %q", id)
			continue
		}
		for _, k := range []string{"type", "label", "style", "custom_id"} {
			if g[k] != w[k] {
				t.Errorf("button %q %s = %v, want %v", id, k, g[k], w[k])
			}
		}
	}
	if len(stub.pins) != 1 || stub.pins[0] != "222/9001" {
		t.Errorf("pins = %v, want [222/9001]", stub.pins)
	}
	m, _ := b.threadCache.master("222")
	if m == nil || len(m.PickerMessageIDs) != 1 || m.PickerMessageIDs[0] != "9001" {
		t.Errorf("cached picker ids = %+v", m)
	}
}

// TestEmitPickerPost_EditsExistingAndDropsStale edits the cached first
// message in place and deletes a stale second one.
func TestEmitPickerPost_EditsExistingAndDropsStale(t *testing.T) {
	stub := &autocreateRESTStub{}
	b := &Bot{rest: stub, threadCache: newThreadCache(filepath.Join(t.TempDir(), "threads.json"))}
	b.threadCache.ensureMaster("333", "222")
	b.threadCache.setPickerMessageIDs("222", []string{"801", "802"})

	entries := []threadCacheEntry{{ThreadID: "601", Label: "Hundo"}}
	b.emitPickerPost(&collectingReporter{}, "222", &threadPickerDef{EmbedTitle: "T"}, entries, nil, applyAutocreateOptions{}, &applyAutocreateResult{})

	if len(stub.updates) != 1 || stub.updates[0].channel != 222 || stub.updates[0].message != 801 {
		t.Fatalf("updates = %+v, want one edit of 222/801", stub.updates)
	}
	up := stub.updates[0].update
	if up.Embeds == nil || len(*up.Embeds) != 1 || (*up.Embeds)[0].Title != "T" {
		t.Errorf("edit embeds = %+v", up.Embeds)
	}
	if up.Components == nil {
		t.Fatal("edit has no components")
	}
	if _, ok := buttonsByCustomID(t, *up.Components)["poracle:thread:222:601:join"]; !ok {
		t.Errorf("edit components lack the join button")
	}
	if len(stub.sent) != 0 {
		t.Errorf("sent %d fresh messages, want 0", len(stub.sent))
	}
	if len(stub.deletedMsgs) != 1 || stub.deletedMsgs[0] != "222/802" {
		t.Errorf("deleted = %v, want [222/802]", stub.deletedMsgs)
	}
}

// TestEmitPickerPost_FailedEditPostsFresh: a failed edit falls back to a
// fresh post, as before.
func TestEmitPickerPost_FailedEditPostsFresh(t *testing.T) {
	stub := &autocreateRESTStub{updateErr: &rest.Error{Code: 10008}}
	b := &Bot{rest: stub, threadCache: newThreadCache(filepath.Join(t.TempDir(), "threads.json"))}
	b.threadCache.ensureMaster("333", "222")
	b.threadCache.setPickerMessageIDs("222", []string{"801"})
	b.emitPickerPost(&collectingReporter{}, "222", &threadPickerDef{}, []threadCacheEntry{{ThreadID: "601", Label: "A"}}, nil, applyAutocreateOptions{}, nil)
	if len(stub.updates) != 1 || len(stub.sent) != 1 {
		t.Errorf("updates %d sent %d, want 1 and 1", len(stub.updates), len(stub.sent))
	}
	if m, _ := b.threadCache.master("222"); m.PickerMessageIDs[0] != "9001" {
		t.Errorf("picker ids = %v, want [9001]", m.PickerMessageIDs)
	}
}

// TestCascadeChannelDelete_PoracleWebhooksAndChannel deletes only the
// Poracle webhook and then the channel.
func TestCascadeChannelDelete_PoracleWebhooksAndChannel(t *testing.T) {
	stub := &autocreateRESTStub{webhooks: []discord.Webhook{
		unmarshalWebhook(t, `{"id":"700","type":1,"name":"Other","token":"o"}`),
		unmarshalWebhook(t, `{"id":"701","type":1,"name":"Poracle","token":"p"}`),
	}}
	b, _ := webhookTestBot(t, stub)
	errs := b.cascadeChannelDelete("222", true)
	if len(stub.deletedHooks) != 1 || stub.deletedHooks[0] != 701 {
		t.Errorf("deleted hooks = %v, want [701]", stub.deletedHooks)
	}
	if len(stub.deletedChans) != 1 || stub.deletedChans[0] != 222 {
		t.Errorf("deleted channels = %v, want [222]", stub.deletedChans)
	}
	// The unreachable DB makes both tracking deletes fail; nothing else should.
	if len(errs) != 2 {
		t.Errorf("errs = %v, want the 2 DB failures", errs)
	}
}

// TestBuildGuildSnapshot_IndexesRESTResults builds the snapshot from the
// three REST listings.
func TestBuildGuildSnapshot_IndexesRESTResults(t *testing.T) {
	unmarshalGC := func(raw string) discord.GuildChannel {
		var ch discord.UnmarshalChannel
		if err := json.Unmarshal([]byte(raw), &ch); err != nil {
			t.Fatal(err)
		}
		return ch.Channel.(discord.GuildChannel)
	}
	stub := &autocreateRESTStub{
		guildChannels: []discord.GuildChannel{
			unmarshalGC(`{"id":"10","type":4,"guild_id":"333","name":"Gent"}`),
			unmarshalGC(`{"id":"11","type":0,"guild_id":"333","name":"alerts","parent_id":"10"}`),
			unmarshalGC(`{"id":"12","type":0,"guild_id":"333","name":"top"}`),
		},
		activeThreads: []discord.GuildThread{guildThread(t, "20", "11", "")},
		roles:         []discord.Role{{ID: 30, Name: "Admins"}},
	}
	b := &Bot{rest: stub}
	snap := b.buildGuildSnapshot("333")
	if !snap.complete {
		t.Fatal("snapshot incomplete")
	}
	if snap.findCategory("gent") != "10" || snap.findChannel("10", "alerts") != "11" || snap.findChannel("", "top") != "12" {
		t.Errorf("channels not indexed: %+v", snap.channelsByParentLowerName)
	}
	if !snap.channelExists("10") || !snap.threadExists("20") || snap.findRole("admins") != "30" {
		t.Errorf("snapshot = %+v", snap)
	}

	bad := b.buildGuildSnapshot("nope")
	if bad.complete || stub.guildCalls != 1 {
		t.Errorf("invalid guild: complete=%v calls=%d, want incomplete with no request", bad.complete, stub.guildCalls)
	}
}

// TestThreadJoin_MemberCheckAndAdd covers the picker-click REST calls.
func TestThreadJoin_MemberCheckAndAdd(t *testing.T) {
	stub := &autocreateRESTStub{}
	b := &Bot{rest: stub}
	if b.isThreadMember("601", "444") {
		t.Error("isThreadMember = true for a non-member")
	}
	if err := b.addThreadMember("601", "444"); err != nil {
		t.Fatal(err)
	}
	if len(stub.threadMemberIn) != 1 || stub.threadMemberIn[0] != "601/444" || len(stub.threadAdds) != 1 || stub.threadAdds[0] != "601/444" {
		t.Errorf("member lookups %v adds %v", stub.threadMemberIn, stub.threadAdds)
	}
	stub.threadMember = &discord.ThreadMember{ThreadID: 601, UserID: 444}
	if !b.isThreadMember("601", "444") {
		t.Error("isThreadMember = false for a member")
	}
	if b.isThreadMember("x", "444") || b.addThreadMember("601", "") == nil {
		t.Error("invalid IDs must be not-a-member / an error")
	}
	if len(stub.threadMemberIn) != 2 || len(stub.threadAdds) != 1 {
		t.Errorf("invalid IDs made requests: lookups %v adds %v", stub.threadMemberIn, stub.threadAdds)
	}
}
