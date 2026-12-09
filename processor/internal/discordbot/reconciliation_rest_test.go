package discordbot

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/dts"
	"github.com/pokemon/poracleng/processor/internal/store"
)

type membersCall struct {
	guild snowflake.ID
	limit int
	after snowflake.ID
}

type roleRemoval struct {
	guild, user, role snowflake.ID
}

type reconSent struct {
	channel snowflake.ID
	msg     discord.MessageCreate
}

// reconRESTStub serves member pages, single members, channels and guilds and
// records role removals, DM channels and messages. Any other REST call
// panics on the nil embedded interface.
type reconRESTStub struct {
	rest.Rest
	memberPages  [][]discord.Member
	membersCalls []membersCall

	members    map[snowflake.ID]discord.Member // GetMember by user ID; missing → 404
	memberErr  error                           // returned by GetMember when set
	memberGets []snowflake.ID

	channels    map[snowflake.ID]string // GetChannel JSON; missing → channelErr or 404
	channelErr  error
	channelGets []snowflake.ID
	guilds      map[snowflake.ID]string // guild name by ID

	removals []roleRemoval
	dms      []snowflake.ID
	sent     []reconSent
}

func (s *reconRESTStub) GetMembers(guildID snowflake.ID, limit int, after snowflake.ID, _ ...rest.RequestOpt) ([]discord.Member, error) {
	s.membersCalls = append(s.membersCalls, membersCall{guildID, limit, after})
	if len(s.memberPages) == 0 {
		return nil, nil
	}
	p := s.memberPages[0]
	s.memberPages = s.memberPages[1:]
	return p, nil
}

func notFound(code int) error {
	return &rest.Error{Code: rest.JSONErrorCode(code), Response: &http.Response{StatusCode: 404}}
}

func (s *reconRESTStub) GetMember(guildID, userID snowflake.ID, _ ...rest.RequestOpt) (*discord.Member, error) {
	s.memberGets = append(s.memberGets, userID)
	if s.memberErr != nil {
		return nil, s.memberErr
	}
	m, ok := s.members[userID]
	if !ok {
		return nil, notFound(10007)
	}
	m.GuildID = guildID
	return &m, nil
}

func (s *reconRESTStub) RemoveMemberRole(guildID, userID, roleID snowflake.ID, _ ...rest.RequestOpt) error {
	s.removals = append(s.removals, roleRemoval{guildID, userID, roleID})
	return nil
}

func (s *reconRESTStub) GetChannel(channelID snowflake.ID, _ ...rest.RequestOpt) (discord.Channel, error) {
	s.channelGets = append(s.channelGets, channelID)
	raw, ok := s.channels[channelID]
	if !ok {
		if s.channelErr != nil {
			return nil, s.channelErr
		}
		return nil, notFound(10003)
	}
	var ch discord.UnmarshalChannel
	if err := json.Unmarshal([]byte(raw), &ch); err != nil {
		return nil, err
	}
	return ch.Channel, nil
}

func (s *reconRESTStub) GetGuild(guildID snowflake.ID, _ bool, _ ...rest.RequestOpt) (*discord.RestGuild, error) {
	name, ok := s.guilds[guildID]
	if !ok {
		return nil, notFound(10004)
	}
	g := &discord.RestGuild{}
	g.ID = guildID
	g.Name = name
	return g, nil
}

func (s *reconRESTStub) CreateDMChannel(userID snowflake.ID, _ ...rest.RequestOpt) (*discord.DMChannel, error) {
	s.dms = append(s.dms, userID)
	var ch discord.DMChannel
	raw := `{"id":"` + strconv.FormatUint(uint64(userID)+1, 10) + `","type":1}`
	if err := json.Unmarshal([]byte(raw), &ch); err != nil {
		return nil, err
	}
	return &ch, nil
}

func (s *reconRESTStub) CreateMessage(channelID snowflake.ID, msg discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	s.sent = append(s.sent, reconSent{channelID, msg})
	return &discord.Message{}, nil
}

func member(id uint64, nick, global, username string, roles ...snowflake.ID) discord.Member {
	m := discord.Member{User: discord.User{ID: snowflake.ID(id), Username: username}, RoleIDs: roles}
	if nick != "" {
		m.Nick = &nick
	}
	if global != "" {
		m.User.GlobalName = &global
	}
	return m
}

func mutated(ms *store.MockHumanStore) []string {
	var out []string
	for _, c := range ms.Calls {
		if c == "Create" || c == "Update" || c == "SetAdminDisable" || c == "Delete" {
			out = append(out, c)
		}
	}
	return out
}

// roleConfig is a non-area-security config with one guild and one user role,
// where losing the role deletes the human.
func roleConfig(mode string) *config.Config {
	cfg := minimalConfig()
	cfg.Discord.Guilds = []string{"111"}
	cfg.Discord.UserRole = []string{"500"}
	cfg.General.RoleCheckMode = mode
	return cfg
}

// TestReconcileMembers_PagesUntilShortPage pages through 1000, 1000 and 3
// members: three requests, each after the last user ID of the page before,
// and 2003 members gathered.
func TestReconcileMembers_PagesUntilShortPage(t *testing.T) {
	sizes := []int{1000, 1000, 3}
	var pages [][]discord.Member
	next := uint64(10_000)
	for _, n := range sizes {
		page := make([]discord.Member, 0, n)
		for range n {
			page = append(page, member(next, "", "", "u"+strconv.FormatUint(next, 10)))
			next++
		}
		pages = append(pages, page)
	}
	stub := &reconRESTStub{memberPages: slices.Clone(pages)}
	cfg := minimalConfig()
	cfg.Discord.Guilds = []string{"111"}
	r := NewReconciliation(stub, store.NewMockHumanStore(), cfg, nil, nil, nil)

	users, err := r.LoadAllGuildUsers()
	if err != nil {
		t.Fatal(err)
	}
	if len(stub.membersCalls) != 3 {
		t.Fatalf("GetMembers calls = %d, want 3", len(stub.membersCalls))
	}
	wantAfter := []snowflake.ID{0, pages[0][999].User.ID, pages[1][999].User.ID}
	for i, c := range stub.membersCalls {
		if c.guild != 111 || c.limit != 1000 || c.after != wantAfter[i] {
			t.Errorf("call %d = %+v, want guild 111, limit 1000, after %v", i, c, wantAfter[i])
		}
	}
	if len(users) != 2003 {
		t.Fatalf("members gathered = %d, want 2003", len(users))
	}
}

// LoadAllGuildUsers keeps the old field mapping: bots are skipped, the name
// is nick, then global name, then username (emoji stripped), and roles carry
// @everyone and merge across guilds.
func TestLoadAllGuildUsers_MapsMembers(t *testing.T) {
	bot := member(4, "", "", "botty")
	bot.User.Bot = true
	stub := &reconRESTStub{memberPages: [][]discord.Member{{
		member(1, "Nick 😀", "Global", "user1", 501),
		member(2, "", "Global2", "user2"),
		member(3, "", "", "user3", 502, 503),
		bot,
	}}}
	cfg := minimalConfig()
	cfg.Discord.Guilds = []string{"111"}
	r := NewReconciliation(stub, store.NewMockHumanStore(), cfg, nil, nil, nil)

	users, err := r.LoadAllGuildUsers()
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 3 || users["4"] != nil {
		t.Fatalf("users = %v, want 1, 2, 3 and no bot", users)
	}
	want := map[string]DiscordUserInfo{
		"1": {Name: "Nick", Roles: []string{"501", "111"}},
		"2": {Name: "Global2", Roles: []string{"111"}},
		"3": {Name: "user3", Roles: []string{"502", "503", "111"}},
	}
	for id, w := range want {
		got := users[id]
		if got == nil || got.Name != w.Name || !sameSet(got.Roles, w.Roles) {
			t.Errorf("user %s = %+v, want %+v", id, got, w)
		}
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// A guild ID that is not a snowflake aborts the sync, as a failed listing
// does, instead of reading as an empty guild whose users all lost the role.
func TestLoadAllGuildUsers_InvalidGuildAborts(t *testing.T) {
	stub := &reconRESTStub{}
	cfg := minimalConfig()
	cfg.Discord.Guilds = []string{"not-a-guild"}
	r := NewReconciliation(stub, store.NewMockHumanStore(), cfg, nil, nil, nil)
	if _, err := r.LoadAllGuildUsers(); err == nil {
		t.Fatal("want an error for an invalid guild ID")
	}
	if len(stub.membersCalls) != 0 {
		t.Fatalf("GetMembers called %d times for an invalid guild", len(stub.membersCalls))
	}
}

// TestReconcile_InvalidHumanIDIsNotDestructive pins the ruling that an ID
// that is not a snowflake is not "left the guild": no REST call is made and
// the human is neither disabled nor deleted, in the single-user reconcile
// and in the periodic sync, in both destructive role_check_modes.
func TestReconcile_InvalidHumanIDIsNotDestructive(t *testing.T) {
	for _, mode := range []string{"disable-user", "delete"} {
		t.Run(mode, func(t *testing.T) {
			cfg := roleConfig(mode)
			cfg.Discord.LostRoleMessage = "bye"
			cfg.Discord.RoleSubscriptions = []config.RoleSubscriptionEntry{{Guild: "111", Roles: map[string]string{"sub": "600"}}}

			ms := store.NewMockHumanStore()
			ms.AddHuman(&store.Human{ID: "not-a-snowflake", Type: "discord:user", Enabled: true, Name: "junk"})
			stub := &reconRESTStub{}
			r := NewReconciliation(stub, ms, cfg, nil, nil, nil)

			r.ReconcileSingleUser("not-a-snowflake", true)
			if len(stub.memberGets) != 0 || len(stub.removals) != 0 || len(stub.dms) != 0 {
				t.Fatalf("REST calls made for an invalid ID: gets %v removals %v dms %v", stub.memberGets, stub.removals, stub.dms)
			}
			if m := mutated(ms); len(m) != 0 {
				t.Fatalf("single-user reconcile mutated the human: %v", m)
			}

			// Periodic sync: the guild lists other users only.
			stub.memberPages = [][]discord.Member{{member(42, "", "", "other")}}
			ms.Calls = nil
			r.SyncDiscordRole(false, false, true)
			if len(stub.memberGets) != 0 || len(stub.removals) != 0 || len(stub.dms) != 0 {
				t.Fatalf("REST calls made for an invalid ID in sync: gets %v removals %v dms %v", stub.memberGets, stub.removals, stub.dms)
			}
			if m := mutated(ms); len(m) != 0 {
				t.Fatalf("periodic sync mutated the human: %v", m)
			}
			if h, _ := ms.Get("not-a-snowflake"); h == nil || h.AdminDisable {
				t.Fatalf("human = %+v, want present and not disabled", h)
			}
		})
	}
}

// An unparseable guild ID in config skips the single-user reconcile: no
// request, and the human is not disabled for holding no roles.
func TestReconcileSingleUser_InvalidGuildIsNotDestructive(t *testing.T) {
	cfg := roleConfig("delete")
	cfg.Discord.Guilds = []string{"111", "bad-guild"}
	ms := store.NewMockHumanStore()
	ms.AddHuman(&store.Human{ID: "42", Type: "discord:user", Enabled: true, Name: "n"})
	stub := &reconRESTStub{}
	r := NewReconciliation(stub, ms, cfg, nil, nil, nil)

	r.ReconcileSingleUser("42", true)
	if len(stub.memberGets) != 0 {
		t.Fatalf("GetMember called %v", stub.memberGets)
	}
	if m := mutated(ms); len(m) != 0 {
		t.Fatalf("human mutated: %v", m)
	}
}

// A real 404 from GetMember still means "not in that guild": the user's
// roles come from nowhere, so losing the role disables them, their
// subscription roles are not touched in a guild they left, and the goodbye
// DM is sent.
func TestReconcileSingleUser_404DisablesUser(t *testing.T) {
	cfg := roleConfig("disable-user")
	cfg.Discord.LostRoleMessage = "bye"
	ms := store.NewMockHumanStore()
	ms.AddHuman(&store.Human{ID: "42", Type: "discord:user", Enabled: true, Name: "n"})
	stub := &reconRESTStub{}
	r := NewReconciliation(stub, ms, cfg, nil, nil, nil)

	r.ReconcileSingleUser("42", true)
	if !slices.Equal(stub.memberGets, []snowflake.ID{42}) {
		t.Fatalf("GetMember calls = %v, want [42]", stub.memberGets)
	}
	if h, _ := ms.Get("42"); h == nil || !h.AdminDisable {
		t.Fatalf("human = %+v, want admin-disabled", h)
	}
	if !slices.Equal(stub.dms, []snowflake.ID{42}) || len(stub.sent) != 1 || stub.sent[0].msg.Content != "bye" || stub.sent[0].channel != 43 {
		t.Fatalf("goodbye: dms %v sent %+v", stub.dms, stub.sent)
	}
}

// A member found in the guild keeps their registration and has their name
// synced from nick → global name → username.
func TestReconcileSingleUser_MemberKeepsRoleAndName(t *testing.T) {
	cfg := roleConfig("delete")
	ms := store.NewMockHumanStore()
	ms.AddHuman(&store.Human{ID: "42", Type: "discord:user", Enabled: true, Name: "n"})
	stub := &reconRESTStub{members: map[snowflake.ID]discord.Member{42: member(42, "", "Global", "user", 500)}}
	r := NewReconciliation(stub, ms, cfg, nil, nil, nil)

	r.ReconcileSingleUser("42", true)
	if slices.Contains(ms.Calls, "Delete") || slices.Contains(ms.Calls, "SetAdminDisable") {
		t.Fatalf("member with the role was removed: %v", ms.Calls)
	}
}

// A non-404 lookup error aborts the single-user reconcile: the guild's roles
// are unknown, so the user must not be disabled, deleted or DM'd as if they
// had lost the role. That includes the "rate limiter closed" error every
// request gets once the REST client is shut down.
func TestReconcileSingleUser_OtherErrorSkipsGuild(t *testing.T) {
	errs := map[string]error{
		"500":                 &rest.Error{Response: &http.Response{StatusCode: 500}},
		"rate limiter closed": errors.New("rate limiter closed"),
	}
	for _, mode := range []string{"disable-user", "delete"} {
		for name, lookupErr := range errs {
			t.Run(mode+"/"+name, func(t *testing.T) {
				cfg := roleConfig(mode)
				cfg.Discord.LostRoleMessage = "bye"
				ms := store.NewMockHumanStore()
				ms.AddHuman(&store.Human{ID: "42", Type: "discord:user", Enabled: true, Name: "n"})
				stub := &reconRESTStub{memberErr: lookupErr}
				r := NewReconciliation(stub, ms, cfg, nil, nil, nil)
				r.ReconcileSingleUser("42", true)
				if len(stub.memberGets) != 1 {
					t.Fatalf("GetMember calls = %v, want one", stub.memberGets)
				}
				if m := mutated(ms); len(m) != 0 {
					t.Fatalf("human mutated after a failed lookup: %v", m)
				}
				if len(stub.dms) != 0 || len(stub.sent) != 0 {
					t.Fatalf("DM sent after a failed lookup: dms %v sent %+v", stub.dms, stub.sent)
				}
			})
		}
	}
}

// Once the bot is shutting down no single-user reconcile runs: no lookup and
// no change, so the closed REST client cannot turn into lost roles.
func TestReconcileSingleUser_SkippedDuringShutdown(t *testing.T) {
	cfg := roleConfig("delete")
	cfg.Discord.CheckRole = true
	ms := store.NewMockHumanStore()
	ms.AddHuman(&store.Human{ID: "42", Type: "discord:user", Enabled: true, Name: "n"})
	stub := &reconRESTStub{}
	r := NewReconciliation(stub, ms, cfg, nil, nil, nil)
	b := &Bot{stopCh: make(chan struct{}), reconciliation: r}
	b.Cfg = cfg
	b.Close()

	r.ReconcileSingleUser("42", true)
	if err := b.ReconcileUserNow("42"); err != nil {
		t.Fatalf("ReconcileUserNow: %v", err)
	}
	b.reconcileMemberEvent(42)
	if b.postRegisterHook() != nil {
		b.postRegisterHook()("42")
	}
	time.Sleep(50 * time.Millisecond) // any goroutine the event path started
	if len(stub.memberGets) != 0 {
		t.Fatalf("GetMember called during shutdown: %v", stub.memberGets)
	}
	if m := mutated(ms); len(m) != 0 {
		t.Fatalf("human mutated during shutdown: %v", m)
	}
}

// RemoveRoles removes only the subscription and exclusive roles the member
// holds; a member missing from a guild (404) is skipped.
func TestRemoveRoles_RemovesHeldSubscriptionRoles(t *testing.T) {
	cfg := minimalConfig()
	cfg.Discord.RoleSubscriptions = []config.RoleSubscriptionEntry{
		{
			Guild:          "111",
			Roles:          map[string]string{"held": "601", "notheld": "602"},
			ExclusiveRoles: []map[string]string{{"team": "603", "other": "604"}},
		},
		{Guild: "222", Roles: map[string]string{"gone": "701"}},
	}
	stub := &reconRESTStub{members: map[snowflake.ID]discord.Member{42: member(42, "", "", "u", 601, 603)}}
	// Guild 222 404s for member 42 (guildScopedStub serves 111 only).
	r := NewReconciliation(&guildScopedStub{reconRESTStub: stub, guild: 111}, store.NewMockHumanStore(), cfg, nil, nil, nil)

	r.RemoveRoles(&store.Human{ID: "42"})
	slices.SortFunc(stub.removals, func(a, b roleRemoval) int { return int(a.role) - int(b.role) })
	want := []roleRemoval{{111, 42, 601}, {111, 42, 603}}
	if !slices.Equal(stub.removals, want) {
		t.Fatalf("removals = %v, want %v", stub.removals, want)
	}

	stub.removals = nil
	r.RemoveRoles(&store.Human{ID: "junk"})
	if len(stub.removals) != 0 {
		t.Fatalf("removals for an invalid ID: %v", stub.removals)
	}
}

// guildScopedStub serves members only in one guild; other guilds 404.
type guildScopedStub struct {
	*reconRESTStub
	guild snowflake.ID
}

func (s *guildScopedStub) GetMember(guildID, userID snowflake.ID, opts ...rest.RequestOpt) (*discord.Member, error) {
	if guildID != s.guild {
		s.memberGets = append(s.memberGets, userID)
		return nil, notFound(10007)
	}
	return s.reconRESTStub.GetMember(guildID, userID, opts...)
}

// SyncDiscordChannels: a 404 disables the channel; an unparseable ID and a
// non-404 error leave it alone; a found channel and thread get their name and
// guild / category / parent notes.
func TestSyncDiscordChannels(t *testing.T) {
	ms := store.NewMockHumanStore()
	for _, h := range []*store.Human{
		{ID: "301", Type: "discord:channel", Name: "old", Enabled: true},
		{ID: "302", Type: "discord:channel", Name: "thread", Enabled: true},
		{ID: "303", Type: "discord:channel", Name: "deleted", Enabled: true},
		{ID: "junk", Type: "discord:channel", Name: "junk", Enabled: true},
	} {
		ms.AddHuman(h)
	}
	stub := &reconRESTStub{
		channels: map[snowflake.ID]string{
			301: `{"id":"301","type":0,"guild_id":"111","name":"alerts","parent_id":"401"}`,
			302: `{"id":"302","type":12,"guild_id":"111","name":"t1","parent_id":"301"}`,
			401: `{"id":"401","type":4,"guild_id":"111","name":"Category"}`,
		},
		guilds: map[snowflake.ID]string{111: "Guild"},
	}
	r := NewReconciliation(stub, ms, minimalConfig(), nil, nil, nil)

	r.SyncDiscordChannels(true, true, true)

	if slices.Contains(stub.channelGets, 0) {
		t.Fatalf("requested channel 0: %v", stub.channelGets)
	}
	for _, id := range []string{"301", "302", "junk"} {
		if h, _ := ms.Get(id); h.AdminDisable {
			t.Errorf("channel %s disabled", id)
		}
	}
	if h, _ := ms.Get("303"); !h.AdminDisable {
		t.Error("channel 303 (404) not disabled")
	}
	want := map[string]map[string]any{
		"301": {"name": "alerts", "notes": "Guild / Category"},
		"302": {"name": "t1", "notes": "Guild / Category / alerts"},
	}
	got := map[string]map[string]any{}
	for _, c := range ms.UpdateCalls {
		got[c.ID] = c.Fields
	}
	for id, w := range want {
		for k, v := range w {
			if got[id][k] != v {
				t.Errorf("channel %s %s = %v, want %v", id, k, got[id][k], v)
			}
		}
	}

	// A non-404 failure only logs.
	ms2 := store.NewMockHumanStore()
	ms2.AddHuman(&store.Human{ID: "303", Type: "discord:channel", Name: "x", Enabled: true})
	stub2 := &reconRESTStub{channelErr: &rest.Error{Code: 50001, Response: &http.Response{StatusCode: 403}}}
	NewReconciliation(stub2, ms2, minimalConfig(), nil, nil, nil).SyncDiscordChannels(true, true, true)
	if h, _ := ms2.Get("303"); h.AdminDisable {
		t.Error("channel disabled on a 403")
	}
}

// SendGreetings renders the DTS greeting and sends its embed to the DM.
func TestSendGreetings_SendsRenderedEmbed(t *testing.T) {
	dir := t.TempDir()
	entries := `[{"type":"greeting","id":"1","platform":"discord","language":"en","default":true,
		"template":{"content":"hi","embed":{"title":"Welcome","description":"use {{prefix}}help","color":255}}}]`
	if err := os.WriteFile(filepath.Join(dir, "dts.json"), []byte(entries), 0o600); err != nil {
		t.Fatal(err)
	}
	ts, err := dts.LoadTemplates(dir, filepath.Join(dir, "none"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := minimalConfig()
	cfg.General.Locale = "en"
	cfg.Discord.Prefix = "!"
	stub := &reconRESTStub{}
	r := NewReconciliation(stub, store.NewMockHumanStore(), cfg, nil, ts, nil)

	r.SendGreetings("42")
	if !slices.Equal(stub.dms, []snowflake.ID{42}) || len(stub.sent) != 1 {
		t.Fatalf("dms %v sent %+v", stub.dms, stub.sent)
	}
	m := stub.sent[0].msg
	if stub.sent[0].channel != 43 || m.Content != "hi" || len(m.Embeds) != 1 ||
		m.Embeds[0].Title != "Welcome" || m.Embeds[0].Description != "use !help" || m.Embeds[0].Color != 255 {
		t.Fatalf("greeting = %+v", m)
	}

	stub.dms = nil
	stub.sent = nil
	r.SendGreetings("junk")
	if len(stub.dms) != 0 || len(stub.sent) != 0 {
		t.Fatalf("greeting sent to an invalid ID: %v %v", stub.dms, stub.sent)
	}
}

// channelAncestors falls back to REST when the cache has no session: a
// thread walks up to its channel and that channel's category, and an ID that
// is not a snowflake stops the walk with no request.
func TestChannelAncestors_RESTFallback(t *testing.T) {
	stub := &reconRESTStub{channels: map[snowflake.ID]string{
		302: `{"id":"302","type":11,"guild_id":"111","name":"t","parent_id":"301"}`,
		301: `{"id":"301","type":0,"guild_id":"111","name":"c","parent_id":"401"}`,
		401: `{"id":"401","type":4,"guild_id":"111","name":"cat"}`,
	}}
	b := &Bot{rest: stub}
	if got := channelAncestors(b, "302"); !slices.Equal(got, []string{"301", "401"}) {
		t.Fatalf("ancestors = %v, want [301 401]", got)
	}
	stub.channelGets = nil
	if got := channelAncestors(b, "junk"); got != nil || len(stub.channelGets) != 0 {
		t.Fatalf("ancestors(junk) = %v, gets %v", got, stub.channelGets)
	}
}
