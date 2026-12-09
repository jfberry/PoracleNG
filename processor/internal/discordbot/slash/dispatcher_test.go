package slash

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/autocomplete"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/mappers"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
	"github.com/pokemon/poracleng/processor/internal/dts"
	"github.com/pokemon/poracleng/processor/internal/gamedata"
	"github.com/pokemon/poracleng/processor/internal/geofence"
	"github.com/pokemon/poracleng/processor/internal/i18n"
	"github.com/pokemon/poracleng/processor/internal/state"
	"github.com/pokemon/poracleng/processor/internal/store"
	"github.com/pokemon/poracleng/processor/internal/tracker"
)

func TestNewDispatcherStoresConfig(t *testing.T) {
	cfg := Config{Enabled: true, Global: true}
	d := NewDispatcher(cfg)
	if !d.cfg.Enabled {
		t.Error("cfg.Enabled lost")
	}
}

func TestHandleCommandSkipsWhenNoCommand(t *testing.T) {
	d := NewDispatcher(Config{})
	// No registration; HandleCommand should return without panic
	d.HandleCommand(nil)
	d.HandleAutocomplete(nil)
	d.HandleCommand(&events.ApplicationCommandInteractionCreate{})
	d.HandleAutocomplete(&events.AutocompleteInteractionCreate{})
}

// commandEvent decodes a slash command interaction and wraps it in the
// gateway event, answering through respond.
func commandEvent(t *testing.T, payload string, respond events.InteractionResponderFunc) *events.ApplicationCommandInteractionCreate {
	t.Helper()
	var i discord.ApplicationCommandInteraction
	if err := json.Unmarshal([]byte(payload), &i); err != nil {
		t.Fatal(err)
	}
	return &events.ApplicationCommandInteractionCreate{
		GenericEvent:                  events.NewGenericEvent(nil, 0, 0),
		ApplicationCommandInteraction: i,
		Respond:                       respond,
	}
}

// recordedResponse is one call to an event's responder.
type recordedResponse struct {
	typ  discord.InteractionResponseType
	data discord.InteractionResponseData
}

// interactionsStub records the interaction-token REST calls.
type interactionsStub struct {
	rest.Rest
	appIDs  []snowflake.ID
	tokens  []string
	updates []discord.MessageUpdate
	follows []discord.MessageCreate
}

func (s *interactionsStub) UpdateInteractionResponse(appID snowflake.ID, token string, m discord.MessageUpdate, _ ...rest.RequestOpt) (*discord.Message, error) {
	s.appIDs = append(s.appIDs, appID)
	s.tokens = append(s.tokens, token)
	s.updates = append(s.updates, m)
	return &discord.Message{}, nil
}

func (s *interactionsStub) CreateFollowupMessage(appID snowflake.ID, token string, m discord.MessageCreate, _ ...rest.RequestOpt) (*discord.Message, error) {
	s.follows = append(s.follows, m)
	return &discord.Message{}, nil
}

// HandleCommand defers ephemerally through the event, then edits the
// deferred response over the interaction-token endpoint with the app ID and
// token the interaction carried.
func TestHandleCommand_DefersThenEditsOverREST(t *testing.T) {
	d := NewDispatcher(Config{})
	stub := &interactionsStub{}
	d.Attach(nil, stub, nil, nil, testBundle(t), &config.Config{})

	var got []recordedResponse
	e := commandEvent(t, `{"id":"1","application_id":"77","type":2,"token":"tok-1",
		"channel":{"id":"21","type":1},"channel_id":"21","user":{"id":"31","username":"bob"},
		"data":{"id":"9","name":"no-such-command","type":1}}`,
		func(typ discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
			got = append(got, recordedResponse{typ, data})
			return nil
		})
	d.HandleCommand(e)

	if len(got) != 1 || got[0].typ != discord.InteractionResponseTypeDeferredCreateMessage {
		t.Fatalf("responses = %+v, want one deferral", got)
	}
	if m, ok := got[0].data.(discord.MessageCreate); !ok || m.Flags != discord.MessageFlagEphemeral {
		t.Errorf("deferral data = %#v, want ephemeral", got[0].data)
	}
	if len(stub.updates) != 1 || *stub.updates[0].Content != "🛑 Unknown command." {
		t.Fatalf("edits = %+v", stub.updates)
	}
	if stub.appIDs[0] != 77 || stub.tokens[0] != "tok-1" {
		t.Errorf("edit went to app %v token %q", stub.appIDs[0], stub.tokens[0])
	}
}

// A failed deferral stops the dispatch: nothing else is sent.
func TestHandleCommand_DeferFailureStops(t *testing.T) {
	d := NewDispatcher(Config{})
	stub := &interactionsStub{}
	d.Attach(nil, stub, nil, nil, testBundle(t), &config.Config{})
	e := commandEvent(t, `{"id":"1","application_id":"77","type":2,"token":"tok-1",
		"user":{"id":"31","username":"bob"},"data":{"id":"9","name":"no-such-command","type":1}}`,
		func(discord.InteractionResponseType, discord.InteractionResponseData, ...rest.RequestOpt) error {
			return errors.New("expired")
		})
	d.HandleCommand(e)
	if len(stub.updates)+len(stub.follows) != 0 {
		t.Errorf("sent after a failed deferral: %+v %+v", stub.updates, stub.follows)
	}
}

// Autocomplete answers in the initial response with string choices; an
// unregistered user gets an empty list (not null).
func TestHandleAutocomplete_RespondsWithChoices(t *testing.T) {
	d := dispatcherWithFakeHumans(t, nil)
	var got []recordedResponse
	var i discord.AutocompleteInteraction
	if err := json.Unmarshal([]byte(`{"id":"1","application_id":"77","type":4,"token":"tok",
		"user":{"id":"31","username":"bob"},
		"data":{"id":"9","name":"track","type":1,"options":[{"name":"pokemon","type":3,"value":"pik","focused":true}]}}`), &i); err != nil {
		t.Fatal(err)
	}
	d.HandleAutocomplete(&events.AutocompleteInteractionCreate{
		GenericEvent:            events.NewGenericEvent(nil, 0, 0),
		AutocompleteInteraction: i,
		Respond: func(typ discord.InteractionResponseType, data discord.InteractionResponseData, _ ...rest.RequestOpt) error {
			got = append(got, recordedResponse{typ, data})
			return nil
		},
	})
	if len(got) != 1 || got[0].typ != discord.InteractionResponseTypeAutocompleteResult {
		t.Fatalf("responses = %+v", got)
	}
	res, ok := got[0].data.(discord.AutocompleteResult)
	if !ok || res.Choices == nil || len(res.Choices) != 0 {
		t.Errorf("result = %#v, want an empty choice list", got[0].data)
	}
}

func TestAttachStoresSessionAndDeps(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true})
	deps := &bot.BotDeps{}
	reg := &bot.Registry{}
	bundle := &i18n.Bundle{}
	cfg := &config.Config{}

	rc := struct{ rest.Rest }{}

	d.Attach(nil, rc, deps, reg, bundle, cfg)

	if d.rest != rc {
		t.Error("rest client not stored")
	}
	if d.deps != deps {
		t.Error("deps not stored")
	}
	if d.registry != reg {
		t.Error("registry not stored")
	}
	if d.bundle != bundle {
		t.Error("bundle not stored")
	}
	if d.cfgRoot != cfg {
		t.Error("cfgRoot not stored")
	}
	// Attach should also have populated nameToKey so HandleCommand can route.
	if d.nameToKey == nil {
		t.Error("nameToKey not built by Attach")
	}
}

func TestBuildNameMapCanonicalLookup(t *testing.T) {
	// Bundle without any slash.cmd.* overrides — every command maps to its
	// canonical short name.
	bundle := testBundle(t)
	d := NewDispatcher(Config{})
	d.bundle = bundle
	d.nameToKey = d.buildNameMap()

	got := d.resolveCommandKey("version")
	if got != "cmd.version" {
		t.Errorf("resolveCommandKey(version)=%q, want cmd.version", got)
	}

	if d.resolveCommandKey("not-a-command") != "" {
		t.Error("unknown name should resolve to empty")
	}
}

func TestBuildNameMapHonoursOperatorRename(t *testing.T) {
	// Operator override renamed /version → /poracle-version. Both the
	// canonical and the renamed name should route to "cmd.version" so an
	// admin can hand-edit and live-reload without losing the dispatch.
	bundle := testBundle(t, withOverride("en", "slash.cmd.version", "poracle-version"))
	d := NewDispatcher(Config{})
	d.bundle = bundle
	d.nameToKey = d.buildNameMap()

	if got := d.resolveCommandKey("poracle-version"); got != "cmd.version" {
		t.Errorf("renamed lookup = %q, want cmd.version", got)
	}
	// Canonical name still routes too — useful while migrating.
	if got := d.resolveCommandKey("version"); got != "cmd.version" {
		t.Errorf("canonical lookup = %q, want cmd.version", got)
	}
}

func TestBuildContextSetsCoreFields(t *testing.T) {
	bundle := testBundle(t)
	cfg := &config.Config{}
	cfg.General.Locale = "de"

	d := NewDispatcher(Config{})
	d.bundle = bundle
	d.cfgRoot = cfg

	ic := caller{
		ChannelID: "chan-1",
		GuildID:   "guild-1",
		UserID:    "u-1",
		UserName:  "alice",
		Member:    true,
	}

	ctx, err := d.buildContext(ic, "cmd.version")
	if err != nil {
		t.Fatalf("buildContext err: %v", err)
	}
	if ctx.UserID != "u-1" {
		t.Errorf("UserID=%q", ctx.UserID)
	}
	if ctx.UserName != "alice" {
		t.Errorf("UserName=%q", ctx.UserName)
	}
	if ctx.Platform != "discord" {
		t.Errorf("Platform=%q", ctx.Platform)
	}
	if ctx.ChannelID != "chan-1" {
		t.Errorf("ChannelID=%q", ctx.ChannelID)
	}
	if ctx.GuildID != "guild-1" {
		t.Errorf("GuildID=%q", ctx.GuildID)
	}
	if ctx.IsDM {
		t.Error("IsDM should be false in guild context")
	}
	if ctx.Language != "de" {
		t.Errorf("Language=%q, want de", ctx.Language)
	}
	if ctx.TargetID != "u-1" {
		t.Errorf("TargetID=%q, want u-1", ctx.TargetID)
	}
	if ctx.TargetType != bot.TypeDiscordUser {
		t.Errorf("TargetType=%q, want %q", ctx.TargetType, bot.TypeDiscordUser)
	}
	if ctx.Config != cfg {
		t.Error("Config not wired through")
	}
	if ctx.Translations != bundle {
		t.Error("Translations not wired through")
	}
}

func TestBuildContextDMHasEmptyGuild(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}

	ic := caller{ChannelID: "dm-chan", UserID: "u-2", UserName: "bob"}

	ctx, err := d.buildContext(ic, "cmd.version")
	if err != nil {
		t.Fatalf("buildContext err: %v", err)
	}
	if !ctx.IsDM {
		t.Error("IsDM should be true when GuildID empty")
	}
	if ctx.UserID != "u-2" {
		t.Errorf("UserID=%q, want u-2 (fallback from User, not Member)", ctx.UserID)
	}
}

func TestBuildContextLanguageDefaultsToEnglish(t *testing.T) {
	// Operator config without an explicit locale should not surface as an
	// empty Language string downstream — fall back to "en".
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}

	ic := caller{UserID: "u-3"}

	ctx, _ := d.buildContext(ic, "cmd.version")
	if ctx.Language != "en" {
		t.Errorf("Language=%q, want en", ctx.Language)
	}
}

func TestFormatMapperErrorMapperKey(t *testing.T) {
	// Bundle with a known mapper-error key. formatMapperError should look it up.
	bundle := testBundle(t, withOverride("en", "mapper.err.bad_input", "Bad input: {0}"))
	merr := &mappers.MapperError{Key: "mapper.err.bad_input", Args: []any{"pikachu"}}

	got := formatMapperError(merr, "en", bundle)
	if !strings.Contains(got, "Bad input: pikachu") {
		t.Errorf("formatMapperError=%q, want translated text with arg", got)
	}
	if !strings.HasPrefix(got, "🛑") {
		t.Errorf("formatMapperError=%q, want error-emoji prefix", got)
	}
}

func TestFormatMapperErrorFallsBackToKey(t *testing.T) {
	bundle := testBundle(t) // no mapper-error keys
	merr := &mappers.MapperError{Key: "mapper.err.unknown"}

	got := formatMapperError(merr, "en", bundle)
	// Translator.T returns the key itself when missing; that's the fallback
	// when the i18n bundle has no entry for the mapper error.
	if !strings.Contains(got, "mapper.err.unknown") {
		t.Errorf("formatMapperError=%q, want fallback to key", got)
	}
}

func TestFormatMapperErrorNonMapperError(t *testing.T) {
	// Plain error wraps to the same "🛑 …" shape, using Error() text.
	got := formatMapperError(errors.New("boom"), "en", testBundle(t))
	if got != "🛑 boom" {
		t.Errorf("formatMapperError=%q, want \"🛑 boom\"", got)
	}
}

func TestRegistrationErrorTextHasGuidance(t *testing.T) {
	// Bundle-less call path (defensive: should not panic, must mention
	// "poracle" so unregistered users see what to do).
	got := registrationErrorText(nil, nil, "en", "")
	if !strings.Contains(strings.ToLower(got), "poracle") {
		t.Errorf("registrationErrorText=%q, expected mention of !poracle", got)
	}
}

func TestRegistrationErrorTextDMOnlyWhenNoChannelConfigured(t *testing.T) {
	bundle := testBundle(t,
		withOverride("en", "error.slash.unregistered_dm_only", "🛑 Register first. DM !poracle."),
		withOverride("en", "error.slash.unregistered_with_channel", "🛑 Register first. DM !poracle or use {0}."),
	)
	cfg := &config.Config{}
	// No channels configured → DM-only form even when guildID is set.
	got := registrationErrorText(cfg, bundle, "en", "guild-1")
	if !strings.Contains(got, "DM !poracle") {
		t.Errorf("expected DM-only form, got %q", got)
	}
	if strings.Contains(got, "<#") {
		t.Errorf("did not expect channel mention, got %q", got)
	}
}

func TestRegistrationErrorTextChannelHintWhenSingleChannel(t *testing.T) {
	bundle := testBundle(t,
		withOverride("en", "error.slash.unregistered_dm_only", "🛑 Register first. DM !poracle."),
		withOverride("en", "error.slash.unregistered_with_channel", "🛑 Register first. DM !poracle or use {0}."),
	)
	cfg := &config.Config{}
	cfg.Discord.Channels = []string{"chan-42"}

	got := registrationErrorText(cfg, bundle, "en", "guild-1")
	if !strings.Contains(got, "<#chan-42>") {
		t.Errorf("expected channel mention <#chan-42>, got %q", got)
	}
}

func TestRegistrationErrorTextSkipsHintWhenMultipleChannels(t *testing.T) {
	// Multiple channels — we can't tell which guild they belong to, so
	// degrade to the DM-only message rather than mis-link the user.
	bundle := testBundle(t,
		withOverride("en", "error.slash.unregistered_dm_only", "🛑 Register first. DM !poracle."),
		withOverride("en", "error.slash.unregistered_with_channel", "🛑 Register first. DM !poracle or use {0}."),
	)
	cfg := &config.Config{}
	cfg.Discord.Channels = []string{"chan-1", "chan-2"}

	got := registrationErrorText(cfg, bundle, "en", "guild-1")
	if strings.Contains(got, "<#") {
		t.Errorf("expected no channel mention with multiple channels, got %q", got)
	}
}

func TestRegistrationErrorTextLanguageFallback(t *testing.T) {
	// Bundle has only English keys; a user with lang="de" still gets a
	// usable message via the English fallback.
	bundle := testBundle(t,
		withOverride("en", "error.slash.unregistered_dm_only", "Register first via !poracle (English)."),
	)
	got := registrationErrorText(&config.Config{}, bundle, "de", "")
	if !strings.Contains(got, "English") {
		t.Errorf("expected English fallback for missing German entry, got %q", got)
	}
}

// dispatcherWithSecurity constructs a Dispatcher whose cfgRoot has the given
// command_security mapping (security key → allow list of user/role IDs).
func dispatcherWithSecurity(t *testing.T, security map[string][]string) *Dispatcher {
	t.Helper()
	cfg := &config.Config{}
	cfg.Discord.CommandSecurity = security
	d := NewDispatcher(Config{})
	d.cfgRoot = cfg
	d.bundle = testBundle(t)
	return d
}

// buildInteractionWithRoles is a guild-style invocation with Member populated
// (so userRoles returns the supplied list). Mirrors buildInteraction but
// promotes the User into Member.User and adds Roles.
func buildInteractionWithRoles(userID, guildID string, roles []string) caller {
	return caller{GuildID: guildID, UserID: userID, UserName: userID, Member: true, MemberRoles: roles}
}

func TestCommandAllowedAdminBypass(t *testing.T) {
	// Admin should pass even when command_security would otherwise deny.
	d := dispatcherWithSecurity(t, map[string][]string{
		"monster": {"role-tracker"},
	})
	ic := buildInteractionWithRoles("42", "guild-1", nil)
	if !d.commandAllowed(ic, "cmd.track", true) {
		t.Error("admin should bypass command_security")
	}
}

func TestCommandAllowedRoleGated(t *testing.T) {
	// User has role-tracker, which is the only role allowed for monster.
	// Should pass for cmd.track (mapped to "monster") and fail for cmd.raid
	// (mapped to "raid", which has no allow list configured — so it passes
	// trivially). To make a meaningful negative case, restrict "raid" too.
	d := dispatcherWithSecurity(t, map[string][]string{
		"monster": {"role-tracker"},
		"raid":    {"role-raid-admin"},
	})
	ic := buildInteractionWithRoles("42", "guild-1", []string{"role-tracker"})

	if !d.commandAllowed(ic, "cmd.track", false) {
		t.Error("cmd.track: user with role-tracker should be allowed")
	}
	if d.commandAllowed(ic, "cmd.raid", false) {
		t.Error("cmd.raid: user without role-raid-admin should be denied")
	}
}

func TestCommandAllowedNoRoles(t *testing.T) {
	// User with no roles, but command is restricted — should be denied.
	d := dispatcherWithSecurity(t, map[string][]string{
		"monster": {"role-tracker"},
	})
	ic := buildInteractionWithRoles("42", "guild-1", nil)
	if d.commandAllowed(ic, "cmd.track", false) {
		t.Error("user with no roles should be denied for restricted command")
	}
}

func TestCommandAllowedUnconfiguredCommand(t *testing.T) {
	// No command_security at all — every command should pass (except admin
	// bypass which is moot). cmd.version has no security mapping anyway, so
	// it passes regardless; cmd.track also passes because nothing is
	// configured.
	d := dispatcherWithSecurity(t, nil)
	ic := buildInteractionWithRoles("42", "guild-1", nil)
	if !d.commandAllowed(ic, "cmd.track", false) {
		t.Error("command without security config should be allowed")
	}
	if !d.commandAllowed(ic, "cmd.version", false) {
		t.Error("cmd.version (no security mapping) should always be allowed")
	}
}

func TestCommandAllowedDMHasNoRoles(t *testing.T) {
	// DM-style interaction: Member is nil. userRoles returns nil. Restricted
	// commands fail closed; unrestricted commands still pass.
	d := dispatcherWithSecurity(t, map[string][]string{
		"monster": {"role-tracker"},
	})
	ic := buildInteraction("42", "") // DM: User populated, Member nil
	if ic.Member {
		t.Fatal("test setup: expected DM-style interaction with no member data")
	}
	if d.commandAllowed(ic, "cmd.track", false) {
		t.Error("DM with no roles should be denied for restricted command")
	}
	// Unrestricted command still passes via the empty securityName path.
	if !d.commandAllowed(ic, "cmd.version", false) {
		t.Error("DM should still allow commands with no security mapping")
	}
}

func TestCommandAllowedUserIDInAllowList(t *testing.T) {
	// command_security allow lists can name user IDs directly (not just role
	// IDs). User 42 is explicitly named for "monster", so they pass even
	// with no roles attached.
	d := dispatcherWithSecurity(t, map[string][]string{
		"monster": {"42"},
	})
	ic := buildInteractionWithRoles("42", "guild-1", nil)
	if !d.commandAllowed(ic, "cmd.track", false) {
		t.Error("user named directly in allow list should be allowed")
	}
}

func TestLookupRolesDMNoGuildsConfigured(t *testing.T) {
	d := NewDispatcher(Config{})
	ic := buildInteraction("42", "") // DM: no Member
	// No cfgRoot wired and no session — DM branch can't fetch
	// anything, returns nil. Standalone Dispatcher (no Attach call)
	// pins the safe fall-through.
	if got := d.lookupRoles(ic, "42"); got != nil {
		t.Errorf("lookupRoles(DM, unwired)=%v, want nil", got)
	}
}

func TestLookupRolesGuildUsesMemberRoles(t *testing.T) {
	d := NewDispatcher(Config{})
	ic := buildInteractionWithRoles("42", "guild-1", []string{"r1", "r2"})
	got := d.lookupRoles(ic, "42")
	// The guild ID is appended: it is the @everyone role, which Discord
	// omits from member.Roles.
	if len(got) != 3 || got[0] != "r1" || got[1] != "r2" || got[2] != "guild-1" {
		t.Errorf("lookupRoles=%v, want [r1 r2 guild-1]", got)
	}
}

// --- autocomplete dispatcher helpers ---

// testInv builds an autocomplete Invocation: cmd's focused option opt holds
// focused, sub is the invoked sub-command ("" for none), sib are the other
// string options.
func testInv(cmd, opt, focused, sub string, sib map[string]string) slashopt.Invocation {
	inv := slashopt.Invocation{
		Command: cmd,
		Sub:     sub,
		Focused: opt,
		Options: map[string]slashopt.Value{opt: {Type: slashopt.OptionString, Str: focused}},
	}
	for k, v := range sib {
		inv.Options[k] = slashopt.Value{Type: slashopt.OptionString, Str: v}
	}
	return inv
}

func TestNewDispatcherRegistersAutocompleteListers(t *testing.T) {
	// The constructor must wire the three built-in listers so HandleAutocomplete
	// can route tracking/area/profile options without further setup.
	d := NewDispatcher(Config{})
	if d.autocompleteRegistry == nil {
		t.Fatal("autocompleteRegistry not constructed")
	}
	for _, name := range []string{"tracking", "areas", "profiles"} {
		if d.autocompleteRegistry.Lookup(name) == nil {
			t.Errorf("lister %q not registered", name)
		}
	}
}

func TestDtsTypeForKnownMappings(t *testing.T) {
	cases := map[string]string{
		"track":     "monster",
		"fort":      "fort-update",
		"raid":      "raid",
		"egg":       "egg",
		"quest":     "quest",
		"invasion":  "invasion",
		"lure":      "lure",
		"nest":      "nest",
		"gym":       "gym",
		"maxbattle": "maxbattle",
	}
	for cmd, want := range cases {
		if got := dtsTypeFor(cmd); got != want {
			t.Errorf("dtsTypeFor(%q)=%q, want %q", cmd, got, want)
		}
	}
}

func TestRouteAutocompleteUnknownTupleReturnsNil(t *testing.T) {
	// An option name we don't recognise should return nil — the caller still
	// emits an empty autocomplete response, but we don't fabricate suggestions.
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	got := d.routeAutocomplete(testInv("track", "unknownopt", "abc", "", nil), "", "en")
	if got != nil {
		t.Errorf("unknown opt: got %v, want nil", got)
	}
}

func TestUserstateAutocompleteUnknownListerReturnsNil(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	got := d.userstateAutocomplete("", "no-such-lister", "", "")
	if got != nil {
		t.Errorf("unknown lister: got %v, want nil", got)
	}
}

// boostRouteDeps builds a minimal BotDeps with translated pokemon/items/grunts
// and a primed RecentActivity tracker — used for testing dispatcher routing
// of the recent-activity boost across /maxbattle, /quest, and /invasion.
func boostRouteDeps(t *testing.T) *bot.BotDeps {
	t.Helper()
	bundle := i18n.NewBundle()
	bundle.AddTranslator(i18n.NewTranslator("en", map[string]string{
		"poke_25":      "Pikachu",
		"poke_6":       "Charizard",
		"poke_150":     "Mewtwo",
		"item_706":     "Golden Razz Berry",
		"poke_type_10": "Fire",
		"poke_type_11": "Water",
	}))
	bundle.LinkFallbacks()
	gd := &gamedata.GameData{
		Monsters: map[gamedata.MonsterKey]*gamedata.Monster{
			{ID: 25, Form: 0}:  {PokemonID: 25},
			{ID: 6, Form: 0}:   {PokemonID: 6},
			{ID: 150, Form: 0}: {PokemonID: 150},
		},
		Items: map[int]*gamedata.Item{
			706: {ItemID: 706},
		},
		Grunts: map[int]*gamedata.Grunt{
			1: {Template: "CHARACTER_FIRE_GRUNT_MALE", TypeID: 10},
			2: {Template: "CHARACTER_WATER_GRUNT_FEMALE", TypeID: 11},
		},
	}
	ra := tracker.NewRecentActivity()
	ra.RecordMaxBattleBoss(150)
	ra.RecordQuestPokemon(6)
	ra.RecordQuestCandy(25)
	ra.RecordQuestMega(6)
	ra.RecordQuestItem(706)
	ra.RecordInvasionGrunt(11) // TypeID = 11 (Water)
	return &bot.BotDeps{
		Translations:   bundle,
		GameData:       gd,
		Cfg:            &config.Config{},
		RecentActivity: ra,
	}
}

func TestRouteAutocomplete_MaxBattlePokemon_BoostsRecentActivity(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	out := d.routeAutocomplete(testInv("maxbattle", "pokemon", "", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Mewtwo" {
		t.Errorf("/maxbattle pokemon empty focused: first=%+v, want Mewtwo (RecentActivity-active)", firstName(out))
	}
}

func TestRouteAutocomplete_QuestPokemon_BoostsRecentActivity(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	out := d.routeAutocomplete(testInv("quest", "pokemon", "", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Charizard" {
		t.Errorf("/quest pokemon empty focused: first=%+v, want Charizard", firstName(out))
	}
}

func TestRouteAutocomplete_QuestCandy_BoostsRecentActivity(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	out := d.routeAutocomplete(testInv("quest", "candy", "", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Pikachu" {
		t.Errorf("/quest candy empty focused: first=%+v, want Pikachu", firstName(out))
	}
}

func TestRouteAutocomplete_QuestMegaEnergy_BoostsRecentActivity(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	out := d.routeAutocomplete(testInv("quest", "mega_energy", "", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Charizard" {
		t.Errorf("/quest mega_energy empty focused: first=%+v, want Charizard", firstName(out))
	}
}

func TestRouteAutocomplete_QuestItem_BoostsRecentActivity(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	out := d.routeAutocomplete(testInv("quest", "item", "", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Golden Razz Berry" {
		t.Errorf("/quest item empty focused: first=%+v, want Golden Razz Berry", firstName(out))
	}
}

func TestRouteAutocomplete_InvasionGruntType_BoostsRecentActivity(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	out := d.routeAutocomplete(testInv("invasion", "grunt_type", "", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Water Grunt" {
		t.Errorf("/invasion grunt_type empty focused: first=%+v, want Water Grunt (TypeID 11)", firstName(out))
	}
}

// On non-empty focused the boost stays out of the way — the user is
// typing a specific search, not browsing for active entities.
func TestRouteAutocomplete_QuestPokemon_NonEmptyFocusedNoBoost(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = boostRouteDeps(t)
	// Search for "pika" — RecentActivity has Charizard (6), so a non-typed
	// boost would surface it first. With typed search active, the underlying
	// Pokemon autocomplete should put Pikachu first.
	out := d.routeAutocomplete(testInv("quest", "pokemon", "pika", "", nil), "", "en")
	if len(out) == 0 || out[0].Label != "Pikachu" {
		t.Errorf("non-empty focused 'pika': first=%+v, want Pikachu (no boost)", firstName(out))
	}
}

// Nil RecentActivity must not crash; route falls back to the underlying
// autocomplete provider unchanged.
func TestRouteAutocomplete_NilRecentActivity_Survives(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	deps := boostRouteDeps(t)
	deps.RecentActivity = nil
	d.deps = deps
	out := d.routeAutocomplete(testInv("maxbattle", "pokemon", "", "", nil), "", "en")
	if len(out) == 0 {
		t.Errorf("/maxbattle pokemon with nil RecentActivity: got empty, want fallthrough to Pokemon autocomplete")
	}
}

func firstName(c []autocomplete.Choice) string {
	if len(c) == 0 {
		return "<empty>"
	}
	return c[0].Label
}

// costumeFormRouteDeps builds a minimal BotDeps with a translated pokemon,
// costumes, and forms, plus a primed RecentActivity tracker — used for
// testing the /track form and /track costume recency boost that cascades
// from the sibling `pokemon` option.
func costumeFormRouteDeps(t *testing.T) *bot.BotDeps {
	t.Helper()
	bundle := i18n.NewBundle()
	bundle.AddTranslator(i18n.NewTranslator("en", map[string]string{
		"poke_25":   "Pikachu",
		"costume_1": "Holiday 2016",
		"costume_8": "Flying",
		"form_598":  "Normal",
		"form_680":  "Winter 2023",
	}))
	bundle.LinkFallbacks()
	gd := &gamedata.GameData{
		Costumes: map[int]gamedata.CostumeInfo{
			1: {ID: 1, Name: "Holiday 2016"},
			8: {ID: 8, Name: "Flying"},
		},
		Monsters: map[gamedata.MonsterKey]*gamedata.Monster{
			{ID: 25, Form: 598}: {PokemonID: 25},
			{ID: 25, Form: 680}: {PokemonID: 25},
		},
	}
	ra := tracker.NewRecentActivity()
	ra.RecordCostume(25, 1) // "Holiday 2016" — sorts after "Flying", proves boost
	ra.RecordForm(25, 680)  // "Winter 2023" — sorts after "Normal", proves boost
	return &bot.BotDeps{Translations: bundle, GameData: gd, Cfg: &config.Config{}, RecentActivity: ra}
}

func TestRouteAutocomplete_TrackCostume_BoostsRecentForPokemon(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = costumeFormRouteDeps(t)
	sib := map[string]string{"pokemon": "pikachu"}
	out := d.routeAutocomplete(testInv("track", "costume", "", "", sib), "", "en")
	if len(out) == 0 || out[0].Label != "Holiday 2016" {
		t.Errorf("/track costume empty focused: first=%+v, want Holiday 2016 (recent costume 1 for pikachu)", firstName(out))
	}
}

func TestRouteAutocomplete_TrackForm_BoostsRecentForPokemon(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = costumeFormRouteDeps(t)
	sib := map[string]string{"pokemon": "pikachu"}
	out := d.routeAutocomplete(testInv("track", "form", "", "", sib), "", "en")
	if len(out) == 0 || out[0].Label != "Winter 2023" {
		t.Errorf("/track form empty focused: first=%+v, want Winter 2023 (recent form 680 for pikachu)", firstName(out))
	}
}

func TestRouteAutocomplete_TrackCostume_NoPokemonNoBoost(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = costumeFormRouteDeps(t)
	// No sibling pokemon → flat alphabetical list ("Flying" first), recency not
	// applied. The recent costume ("Holiday 2016", id 1) must NOT be boosted to
	// the top.
	out := d.routeAutocomplete(testInv("track", "costume", "", "", map[string]string{"pokemon": ""}), "", "en")
	if len(out) == 0 || out[0].Label != "Flying" {
		t.Errorf("/track costume with no pokemon should be flat/alphabetical (Flying first), got first=%+v", firstName(out))
	}
}

func TestRouteAutocomplete_RaidCostume_BoostsRecentForBoss(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	deps := costumeFormRouteDeps(t)
	// Replace the shared deps' RecentActivity with a fresh tracker that only
	// primes the RAID costume bucket, leaving the SPAWN costume bucket empty.
	// This discriminates the two buckets: if the dispatcher's /raid costume
	// case ever regresses to calling RecentCostumes (spawn) instead of
	// RecentRaidCostumes (raid), this test must fail rather than accidentally
	// pass via a shared/primed spawn bucket.
	//
	// id 1 "Holiday 2016" sorts after the alphabetical-first base entry
	// ("Flying", id 8), so a first-result match proves boosting rather
	// than alphabetical order.
	deps.RecentActivity = tracker.NewRecentActivity()
	deps.RecentActivity.RecordRaidCostume(25, 1)
	d.deps = deps
	sib := map[string]string{"boss": "pikachu"}
	out := d.routeAutocomplete(testInv("raid", "costume", "", "", sib), "", "en")
	if len(out) == 0 || out[0].Label != "Holiday 2016" {
		t.Errorf("/raid costume empty focused: first=%+v, want Holiday 2016 (recent raid costume 1 for pikachu)", firstName(out))
	}
}

func TestRouteAutocomplete_RaidForm_BoostsRecentForBoss(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	deps := costumeFormRouteDeps(t)
	// Replace the shared deps' RecentActivity with a fresh tracker that only
	// primes the RAID form bucket, leaving the SPAWN form bucket empty. This
	// discriminates the two buckets: if the dispatcher's /raid form case ever
	// regresses to calling RecentForms (spawn) instead of RecentRaidForms
	// (raid), this test must fail rather than accidentally pass via a
	// shared/primed spawn bucket.
	//
	// form 680 "Winter 2023" sorts after the alphabetical-first base entry
	// ("Normal", form 598), so a first-result match proves boosting rather
	// than alphabetical order.
	deps.RecentActivity = tracker.NewRecentActivity()
	deps.RecentActivity.RecordRaidForm(25, 680)
	d.deps = deps
	sib := map[string]string{"boss": "pikachu"}
	out := d.routeAutocomplete(testInv("raid", "form", "", "", sib), "", "en")
	if len(out) == 0 || out[0].Label != "Winter 2023" {
		t.Errorf("/raid form empty focused: first=%+v, want Winter 2023 (recent raid form)", firstName(out))
	}
}

// Both /profile settime and /summary … settime expose `times`, so the single
// route must answer for either command.
func TestRouteAutocompleteTimesIsRouted(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}

	for _, cmd := range []string{"profile", "summary"} {
		got := d.routeAutocomplete(testInv(cmd, "times", "wee", "", nil), "", "en")
		if len(got) == 0 {
			t.Fatalf("/%s times returned no choices — route not wired", cmd)
		}
		var weekday bool
		for _, c := range got {
			if v := c.Value; strings.HasPrefix(v, "weekday") {
				weekday = true
			}
		}
		if !weekday {
			t.Errorf("/%s times: expected a weekday completion, got %v", cmd, got)
		}
	}
}

// The (help, topic) tuple must be routed. Before this, the option declared
// Autocomplete:true but no case matched, so Discord received an empty
// response and showed "no options" no matter what the user typed.
func TestRouteAutocompleteHelpTopicIsRouted(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dts.json"), []byte(`[
		{"type":"help","id":"track","platform":"","language":"","template":{"x":1}},
		{"type":"help","id":"area","platform":"","language":"","template":{"x":1}}
	]`), 0644); err != nil {
		t.Fatal(err)
	}
	fb := filepath.Join(dir, "fb")
	if err := os.MkdirAll(fb, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fb, "dts.json"), []byte(`[]`), 0644); err != nil {
		t.Fatal(err)
	}
	ts, err := dts.LoadTemplates(dir, fb)
	if err != nil {
		t.Fatalf("LoadTemplates: %v", err)
	}

	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = &bot.BotDeps{DTS: ts}

	got := d.routeAutocomplete(testInv("help", "topic", "", "", nil), "", "en")
	if len(got) == 0 {
		t.Fatal("help/topic returned no choices — the route is not wired")
	}
	var found bool
	for _, c := range got {
		if c.Value == "track" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected the 'track' help topic, got %v", got)
	}

}

// areaRouteDeps wires a human with one selected area ("london") against a
// state snapshot offering three user-selectable fences.
func areaRouteDeps(t *testing.T) *bot.BotDeps {
	t.Helper()
	humans := store.NewMockHumanStore()
	humans.AddHuman(&store.Human{ID: "discord:user:42", Area: []string{"london"}})
	mgr := state.NewManager()
	mgr.Set(&state.State{Fences: []geofence.Fence{
		{Name: "London", UserSelectable: true},
		{Name: "Paris", UserSelectable: true},
		{Name: "Berlin", UserSelectable: true},
	}})
	return &bot.BotDeps{Humans: humans, StateMgr: mgr, Cfg: &config.Config{}, Translations: i18n.NewBundle()}
}

func TestRouteAutocompleteAreaAddOffersUnselectedAreas(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = areaRouteDeps(t)

	out := d.routeAutocomplete(testInv("area", "area", "", "add", nil), "discord:user:42", "en")

	got := map[string]bool{}
	for _, c := range out {
		got[c.Label] = true
	}
	if got["London"] {
		t.Errorf("/area add offered an already-selected area: %v", got)
	}
	if !got["Paris"] || !got["Berlin"] {
		t.Errorf("/area add missing addable areas: %v", got)
	}
}

func TestRouteAutocompleteAreaRemoveOffersSelectedAreas(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = areaRouteDeps(t)

	out := d.routeAutocomplete(testInv("area", "area", "", "remove", nil), "discord:user:42", "en")

	if len(out) != 1 || !strings.EqualFold(out[0].Label, "london") {
		t.Fatalf("/area remove choices = %v, want just the selected area", out)
	}
}

// The tracker `areas:` option overrides the rule's areas outright, so every
// area available to the user is a legal value — including ones they already
// have selected. parseOverride validates against exactly that set.
func TestRouteAutocompleteTrackerAreasOffersAllAvailable(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = areaRouteDeps(t)

	out := d.routeAutocomplete(testInv("track", "areas", "", "", nil), "discord:user:42", "en")

	got := map[string]bool{}
	for _, c := range out {
		got[c.Label] = true
	}
	if !got["London"] || !got["Paris"] || !got["Berlin"] {
		t.Errorf("tracker areas: want every available area, got %v", got)
	}
}

// Picking a second area must append to what's already typed, not replace
// it — Discord overwrites the whole option with the chosen value.
func TestRouteAutocompleteTrackerAreasAppendsToTypedList(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = areaRouteDeps(t)

	out := d.routeAutocomplete(testInv("track", "areas", "London,", "", nil), "discord:user:42", "en")

	if len(out) != 2 {
		t.Fatalf("got %d choices, want 2 (London already typed): %v", len(out), out)
	}
	for _, c := range out {
		v := c.Value
		if !strings.HasPrefix(v, "London,") {
			t.Errorf("choice %q would replace the typed list instead of appending", v)
		}
	}
}

// With nothing committed yet, a composing picker still offers bare values.
func TestRouteAutocompleteAreaAddBareValueWhenNothingTyped(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = areaRouteDeps(t)

	out := d.routeAutocomplete(testInv("area", "area", "pa", "add", nil), "discord:user:42", "en")

	if len(out) != 1 || out[0].Value != "Paris" {
		t.Fatalf("got %v, want a single bare Paris choice", out)
	}
}

// /area add and /area remove both hold a comma-separated list, so each pick
// must append to what's already there rather than replace it.
func TestRouteAutocompleteAreaSubcommandsAppend(t *testing.T) {
	for _, tc := range []struct {
		sub     string
		focused string
		want    []string
	}{
		{"add", "Paris,", []string{"Paris,Berlin"}},
		{"remove", "london,", nil}, // only london is selected, and it's taken
	} {
		t.Run(tc.sub, func(t *testing.T) {
			d := NewDispatcher(Config{})
			d.bundle = testBundle(t)
			d.cfgRoot = &config.Config{}
			d.deps = areaRouteDeps(t)

			out := d.routeAutocomplete(testInv("area", "area", tc.focused, tc.sub, nil), "discord:user:42", "en")

			var got []string
			for _, c := range out {
				v := c.Value
				got = append(got, v)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("values = %v, want %v", got, tc.want)
			}
		})
	}
}

// The remove picker reads from the human record, which stores lowercase
// names; both pickers should show the fence's display casing.
func TestRouteAutocompleteAreaRemoveUsesDisplayCasing(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	d.deps = areaRouteDeps(t)

	out := d.routeAutocomplete(testInv("area", "area", "", "remove", nil), "discord:user:42", "en")

	if len(out) != 1 || out[0].Label != "London" {
		t.Fatalf("got %v, want the display-cased London", out)
	}
}

// A /raid form invocation cascades from the sibling boss option: the choices
// are that boss's named forms, exactly as the form autocomplete yields for the
// same input.
func TestRouteAutocomplete_UsesInvocation(t *testing.T) {
	d := NewDispatcher(Config{})
	d.bundle = testBundle(t)
	d.cfgRoot = &config.Config{}
	bundle := i18n.NewBundle()
	bundle.AddTranslator(i18n.NewTranslator("en", map[string]string{
		"poke_150": "Mewtwo",
		"form_900": "Armored",
		"form_901": "Shadow",
	}))
	bundle.LinkFallbacks()
	d.deps = &bot.BotDeps{
		Translations: bundle,
		Cfg:          &config.Config{},
		GameData: &gamedata.GameData{Monsters: map[gamedata.MonsterKey]*gamedata.Monster{
			{ID: 150, Form: 0}:   {PokemonID: 150},
			{ID: 150, Form: 900}: {PokemonID: 150, FormID: 900},
			{ID: 150, Form: 901}: {PokemonID: 150, FormID: 901},
		}},
	}

	inv := slashopt.Invocation{
		Command: "raid",
		Focused: "form",
		Options: map[string]slashopt.Value{
			"boss": {Type: slashopt.OptionString, Str: "mewtwo"},
			"form": {Type: slashopt.OptionString, Str: "arm"},
		},
	}
	got := d.routeAutocomplete(inv, "discord:user:1", "en")
	want := autocomplete.Form(context.Background(), d.deps, "mewtwo", "arm", "en")
	if len(want) != 1 || want[0].Label != "Armored" {
		t.Fatalf("fixture sanity: Form = %+v, want one Armored choice", want)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("routeAutocomplete = %+v, want %+v", got, want)
	}
}

func TestChoicesToDisgo(t *testing.T) {
	if got := choicesToDisgo(nil); got != nil {
		t.Errorf("nil in: got %v, want nil", got)
	}
	if got := choicesToDisgo([]autocomplete.Choice{}); got == nil || len(got) != 0 {
		t.Errorf("empty in: got %#v, want non-nil empty slice", got)
	}
	got := choicesToDisgo([]autocomplete.Choice{{Label: "Pikachu", Value: "pikachu"}})
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	c, ok := got[0].(discord.AutocompleteChoiceString)
	if !ok || c.Name != "Pikachu" || c.Value != "pikachu" {
		t.Errorf("got %#v", got[0])
	}
	// The wire shape Discord receives: {"name":..., "value":...}.
	raw, _ := json.Marshal(got[0])
	if string(raw) != `{"name":"Pikachu","value":"pikachu"}` {
		t.Errorf("wire = %s", raw)
	}
}
