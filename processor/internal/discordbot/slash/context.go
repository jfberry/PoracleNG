package slash

import (
	"slices"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/snowflake/v2"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// discordLocaleToPoracle maps a Discord client locale to the Poracle language
// code used by the i18n bundle. Currently ships the common-European subset;
// expand as additional translations land. Unmapped locales fall through to
// [general] locale.
//
// The map intentionally uses the typed discord.Locale constants (not the
// raw string values like "de" or "fr") so a compile error catches any rename
// in the upstream library.
var discordLocaleToPoracle = map[discord.Locale]string{
	discord.LocaleGerman:    "de",
	discord.LocaleFrench:    "fr",
	discord.LocaleSpanishES: "es",
	discord.LocaleItalian:   "it",
}

// caller is who invoked an interaction and where, with Poracle's string IDs.
type caller struct {
	ChannelID string
	GuildID   string // "" for a DM
	UserID    string
	UserName  string
	Locale    discord.Locale
	// Member is true for a guild interaction, which carries the member's
	// roles; MemberRoles is then the role list Discord sent.
	Member      bool
	MemberRoles []string
}

// callerFrom reads the caller out of a disgo interaction. Missing parts
// (no channel, no user) come out empty.
func callerFrom(i discord.Interaction) caller {
	var c caller
	if i == nil {
		return c
	}
	if ch := i.Channel(); ch.MessageChannel != nil {
		c.ChannelID = idString(ch.ID())
	}
	if g := i.GuildID(); g != nil {
		c.GuildID = idString(*g)
	}
	c.Locale = i.Locale()
	if m := i.Member(); m != nil {
		c.Member = true
		c.UserID = idString(m.User.ID)
		c.UserName = m.User.Username
		c.MemberRoles = make([]string, 0, len(m.RoleIDs))
		for _, r := range m.RoleIDs {
			c.MemberRoles = append(c.MemberRoles, idString(r))
		}
		return c
	}
	u := interactionUser(i)
	c.UserID = idString(u.ID)
	c.UserName = u.Username
	return c
}

// interactionUser returns the invoking user, or the zero User when the
// payload carried neither user nor member (disgo's User() would panic).
func interactionUser(i discord.Interaction) (u discord.User) {
	defer func() {
		if recover() != nil {
			u = discord.User{}
		}
	}()
	return i.User()
}

// idString renders a snowflake, "" for the zero ID.
func idString(id snowflake.ID) string {
	if id == 0 {
		return ""
	}
	return disgoutil.IDString(id)
}

// buildContext assembles a CommandContext for a slash dispatch.
//
// Wires the full BotDeps graph through, resolves the user's language using
// the chain human.Language → Discord client locale → [general] locale → "en",
// loads identity and area/location state from the Human store, and populates
// the admin flag.
//
// Returns (ctx, nil) on success. The error return path is reserved for future
// per-command guild/channel validation (BuildTarget-style overrides).
func (d *Dispatcher) buildContext(c caller, cmdKey string) (*bot.CommandContext, error) {
	_ = cmdKey // reserved — later phases may use this for per-command overrides

	userID := c.UserID
	userName := c.UserName

	// Load the full human record if available. nil result means unregistered,
	// which is allowed at this stage — the dispatcher's registration check
	// runs after buildContext and decides whether to gate the command. The
	// full Get (vs GetLite) is needed because /tracked and other read-only
	// commands inspect ctx.HasArea / ctx.HasLocation, which require the lat,
	// lon, and area JSON columns that GetLite skips.
	var human *store.Human
	if d.deps != nil && d.deps.Humans != nil && userID != "" {
		human, _ = d.deps.Humans.Get(userID)
	}

	humanLang := ""
	if human != nil {
		humanLang = human.Language
	}
	lang := d.resolveLanguage(c, humanLang)

	// Wire injected deps from BotDeps via the shared constructor so the
	// dispatcher and the text bot stay in lockstep — a new BotDeps field
	// flows into both surfaces from one site. Per-interaction fields are
	// layered on top below; nil deps yields a bare CommandContext that
	// still gets the identity / language / admin fields populated.
	//
	// NB: ctx.Translations falls back to d.bundle when deps is nil so the
	// downstream Tr() lookup doesn't panic on a misconfigured dispatcher.
	ctx := bot.NewCommandContext(d.deps)
	ctx.UserID = userID
	ctx.UserName = userName
	ctx.Platform = "discord"
	ctx.ChannelID = c.ChannelID
	ctx.GuildID = c.GuildID
	ctx.IsDM = c.GuildID == ""
	ctx.IsSlash = true
	ctx.Language = lang
	ctx.IsAdmin = d.isAdmin(userID)
	// Populate the user's role list once per dispatch so per-command
	// feature checks (track's pvp, gym's specificgym) don't have to
	// re-fetch. Same DM-union semantics as the text bot's fetchRoles.
	ctx.UserRoles = d.lookupRoles(c, userID)
	ctx.TargetID = userID
	ctx.TargetName = userName
	ctx.TargetType = bot.TypeDiscordUser
	if ctx.Config == nil {
		ctx.Config = d.cfgRoot
	}
	if ctx.Translations == nil {
		ctx.Translations = d.bundle
	}

	if human != nil {
		// Admin-disabled users are treated as unregistered (role removed,
		// banned). enabled=0 (!stop) just pauses alerts — user is still
		// registered and can run commands like !start, !tracked, !area, etc.
		// Mirrors the gating logic in bot.LookupUserStateFromStore.
		ctx.IsRegistered = !human.AdminDisable
		ctx.ProfileNo = human.CurrentProfileNo
		ctx.HasLocation = human.Latitude != 0 || human.Longitude != 0
		ctx.HasArea = len(human.Area) > 0
	}

	// Geofence + AreaLogic come from the current state snapshot. The text
	// bot does the same lookup in discordbot/bot.go before invoking Run —
	// /area, /track (area pinning), and several other commands consult
	// ctx.AreaLogic / ctx.Fences directly.
	if d.deps != nil && d.deps.StateMgr != nil {
		if st := d.deps.StateMgr.Get(); st != nil {
			ctx.Geofence = st.Geofence
			ctx.Fences = st.Fences
			ctx.AreaLogic = bot.NewAreaLogic(st.Fences, d.cfgRoot)
		}
	}

	return ctx, nil
}

// resolveLanguage walks the language chain: explicit human language → mapped
// Discord client locale → [general] locale → "en". Pass the human's Language
// field directly (empty string when the user has no preference) so the helper
// stays decoupled from the store's Human / HumanLite types.
func (d *Dispatcher) resolveLanguage(c caller, humanLang string) string {
	if humanLang != "" {
		return humanLang
	}
	if mapped, ok := discordLocaleToPoracle[c.Locale]; ok {
		return mapped
	}
	if d.cfgRoot != nil && d.cfgRoot.General.Locale != "" {
		return d.cfgRoot.General.Locale
	}
	return "en"
}

// isAdmin returns true if userID is in the configured Discord admin list.
// Safe to call with an empty userID (returns false) and does not panic on a
// nil cfgRoot.
func (d *Dispatcher) isAdmin(userID string) bool {
	if userID == "" || d.cfgRoot == nil {
		return false
	}
	return slices.Contains(d.cfgRoot.Discord.Admins, userID)
}
