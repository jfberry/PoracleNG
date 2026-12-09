// Package discordbot runs a Discord bot using discordgo for gateway events.
// It receives messages, parses commands, executes them via the bot framework,
// and sends replies back to the channel or DM.
package discordbot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/bot/commands"
	"github.com/pokemon/poracleng/processor/internal/delivery"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	reconcilesentinel "github.com/pokemon/poracleng/processor/internal/discordbot/reconcile"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
	"github.com/pokemon/poracleng/processor/internal/geofence"
	"github.com/pokemon/poracleng/processor/internal/nlp"
)

// slashCachePath returns the on-disk fingerprint cache location for the
// slash dispatcher. Lives next to the other startup-state caches (thread
// cache, autocreate cache, gym state) under config/.cache/.
func slashCachePath(baseDir string) string {
	return filepath.Join(baseDir, "config", ".cache", "slash-fingerprint.json")
}

// Bot is the Discord bot gateway handler.
type Bot struct {
	bot.BotDeps
	session        *discordgo.Session
	rest           rest.Rest // disgo REST client; callers move over from session in a later step
	nlpParser      *nlp.Parser
	reconciliation *Reconciliation
	stopCh         chan struct{}
	threadCache    *threadCache
	autocreateSync *autocreateSyncer
	stopKeepAlive  func()

	// slash routes Discord application-command interactions when
	// [discord.slash_commands].enabled = true. nil when disabled.
	slash *slash.Dispatcher

	// Throttle for PostAdminNoticeThrottled. Map of key → last-posted
	// time. Lazily initialised; guarded by adminThrottleMu.
	adminThrottleMu sync.Mutex
	adminThrottle   map[string]time.Time

	// clickCooldown tracks per-(user, message, button) click times so
	// repeated clicks within 5 seconds get a "slow down" reply instead
	// of double-firing the action. Always non-nil after New.
	clickCooldown *clickCooldownMap
}

// Config holds everything needed to create a Discord bot.
type Config struct {
	Token string
	bot.BotDeps

	// ForceSyncSlash, when true, forces the slash dispatcher to push to
	// Discord regardless of the fingerprint cache. Plumbed from main.go's
	// -sync-slash-commands CLI flag. Has no effect when slash commands are
	// disabled in TOML.
	ForceSyncSlash bool

	// ClearGlobalSlash issues an empty bulk-overwrite against the global
	// app commands at startup. Use when switching from
	// register_globally=true to false to remove the stale global
	// registrations that would otherwise show up alongside the new
	// guild-scoped ones. Plumbed from -clear-global-slash-commands.
	ClearGlobalSlash bool

	// ClearGuildSlash issues an empty bulk-overwrite against every guild
	// in [discord.slash_commands] guilds at startup. Use when switching
	// from register_globally=false to true.
	ClearGuildSlash bool
}

// newRESTClient builds the disgo REST client. It performs no I/O.
func newRESTClient(token string) rest.Rest {
	return rest.New(rest.NewClient(token, rest.WithLogger(disgoutil.NewSlogLogger())))
}

// New creates and starts a Discord bot, retrying transient gateway failures until
// connected or ctx is cancelled. Returns the bot (for shutdown) or an error.
func New(ctx context.Context, cfg Config) (*Bot, error) {
	session, err := discordgo.New("Bot " + cfg.Token)
	if err != nil {
		return nil, err
	}

	b := &Bot{
		BotDeps:       cfg.BotDeps,
		session:       session,
		rest:          newRESTClient(cfg.Token),
		nlpParser:     cfg.NLPParser,
		stopCh:        make(chan struct{}),
		clickCooldown: newClickCooldownMap(),
	}

	b.threadCache = newThreadCache(threadCachePath(cfg.Cfg.BaseDir))
	if err := b.threadCache.load(); err != nil {
		log.Warnf("discord bot: load thread cache: %v", err)
	}

	b.autocreateSync = newAutocreateSyncer()

	session.Identify.Intents = discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentsGuildMembers |
		discordgo.IntentsMessageContent |
		discordgo.IntentsGuildMessageReactions

	// Every handler goes through recoverHandler: discordgo runs each in its
	// own goroutine without a recover, so a panic would end the process.
	session.AddHandler(recoverHandler("MESSAGE_CREATE", b.onMessageCreate))

	// Reconciliation event handlers.
	session.AddHandler(recoverHandler("GUILD_MEMBER_UPDATE", b.onGuildMemberUpdate))
	session.AddHandler(recoverHandler("GUILD_MEMBER_REMOVE", b.onGuildMemberRemove))
	session.AddHandler(recoverHandler("CHANNEL_DELETE", b.onChannelDelete))
	session.AddHandler(recoverHandler("THREAD_DELETE", b.onThreadDelete))

	// Thread-join button interactions.
	session.AddHandler(recoverHandler("INTERACTION_CREATE", b.onInteractionCreate))

	// Construct the slash dispatcher when enabled. Attach binds it to the
	// session and shared deps; the actual ApplicationCommandBulkOverwrite
	// happens after session.Open() so we have an appID to push under.
	// When disabled, b.slash stays nil and onInteractionCreate skips the
	// ApplicationCommand/Autocomplete branches.
	if cfg.Cfg.Discord.SlashCommands.Enabled {
		scope := "guilds=" + fmt.Sprint(cfg.Cfg.Discord.SlashCommands.Guilds)
		if cfg.Cfg.Discord.SlashCommands.RegisterGlobally {
			scope = "global"
		}
		log.Infof("slash: dispatcher enabled, %s, force_sync=%v", scope, cfg.ForceSyncSlash)
		b.slash = slash.NewDispatcher(slash.Config{
			Enabled:   true,
			Global:    cfg.Cfg.Discord.SlashCommands.RegisterGlobally,
			Guilds:    cfg.Cfg.Discord.SlashCommands.Guilds,
			Enable:    cfg.Cfg.Discord.SlashCommands.Enable,
			CachePath: slashCachePath(cfg.Cfg.BaseDir),
			ForceSync: cfg.ForceSyncSlash,
		})
		b.slash.Attach(session, b.newRolesClient(), &b.BotDeps, b.Registry, b.Translations, b.Cfg)
	} else {
		log.Info("slash: dispatcher disabled ([discord.slash_commands] enabled=false)")
	}

	if err := openWithRetry(ctx, session.Open); err != nil {
		session.Close()
		return nil, err
	}

	log.Infof("Discord bot connected as %s", b.botUserName())

	// Slash sync: now that the gateway is open we have an appID. The push
	// runs unconditionally — SyncCommands is idempotent via a fingerprint
	// cache, so a no-op startup costs only a cache read and a log line.
	// To turn slash off entirely set [discord.slash_commands] enabled=false
	// (above gates the dispatcher itself out).
	if appID := b.botUserID(); b.slash != nil && appID != "" {
		b.slash.SetAppID(appID)
		// Clear-purge flags run BEFORE the normal sync so the cache stays
		// consistent: ClearGlobalSlash + the current sync (presumably
		// guild-mode) leaves Discord with no global commands and a fresh
		// guild set; the fingerprint cache afterwards reflects guild-only
		// reality. Ditto in reverse for ClearGuildSlash.
		if cfg.ClearGlobalSlash {
			if err := b.slash.ClearGlobalCommands(); err != nil {
				log.Errorf("slash: clear global commands failed: %v", err)
			}
		}
		if cfg.ClearGuildSlash {
			if err := b.slash.ClearGuildCommands(); err != nil {
				log.Errorf("slash: clear guild commands failed: %v", err)
			}
		}
		if err := b.slash.SyncCommands(); err != nil {
			log.Errorf("slash sync failed: %v", err)
		}
	}

	// Set bot activity/status
	if activity := cfg.Cfg.Discord.Activity; activity != "" {
		if err := session.UpdateGameStatus(0, activity); err != nil {
			log.Warnf("Discord bot: failed to set activity: %v", err)
		}
	}

	// Log guild presence and validate config
	b.logGuildPresence()

	// Initialize reconciliation if check_role is enabled.
	if cfg.Cfg.Discord.CheckRole && cfg.DTS != nil {
		b.reconciliation = NewReconciliation(session, cfg.Humans, cfg.Cfg, cfg.Translations, cfg.DTS, b.StateMgr)
		go b.reconciliationLoop()
	}

	b.stopKeepAlive = startThreadKeepAlive(b, keepAliveTickerDuration(cfg.Cfg.Discord.ThreadKeepAliveIntervalHours))

	return b, nil
}

// logGuildPresence logs which guilds the bot is in and validates
// configured Discord IDs (channels, roles, etc.) at startup.
func (b *Bot) logGuildPresence() {
	// Build lookup maps from all guilds
	presentGuilds := make(map[string]string) // id → name
	allRoles := make(map[string]string)      // id → name
	allChannels := make(map[string]string)   // id → name
	allCategories := make(map[string]string) // id → name

	rc := b.newRolesClient()
	for _, gID := range b.cachedGuildIDs() {
		// The cache may hold no guild names at startup — fetch via REST
		guildName := gID
		if full, err := rc.Guild(gID); err == nil {
			guildName = full.Name
		}
		presentGuilds[gID] = guildName

		// Fetch roles for this guild
		if roles, err := rc.GuildRoles(gID); err == nil {
			for _, r := range roles {
				allRoles[r.ID] = r.Name + " (guild:" + guildName + ")"
			}
		}

		// Fetch channels for this guild
		if channels, err := rc.GuildChannels(gID); err == nil {
			for _, ch := range channels {
				if ch.Type == discordroles.ChannelCategory {
					allCategories[ch.ID] = ch.Name + " (guild:" + guildName + ")"
				}
				allChannels[ch.ID] = "#" + ch.Name + " (guild:" + guildName + ")"
			}
		}
	}

	// Log guild presence (using resolved names)
	var guildNames []string
	for id, name := range presentGuilds {
		guildNames = append(guildNames, id+":"+name)
	}
	if len(guildNames) > 0 {
		log.Infof("Bot is present in guilds %s", strings.Join(guildNames, ", "))
	}

	// Validate configured guilds
	for _, gid := range b.Cfg.Discord.Guilds {
		if _, ok := presentGuilds[gid]; !ok {
			log.Warnf("config: discord.guilds contains %s but bot is not in that guild", gid)
		}
	}

	// Validate channels
	for _, chID := range b.Cfg.Discord.Channels {
		if name, ok := allChannels[chID]; ok {
			log.Infof("config: discord.channels %s → %s ✓", chID, name)
		} else {
			log.Warnf("config: discord.channels %s — NOT FOUND in any guild", chID)
		}
	}

	// Validate DM log channel
	if b.Cfg.Discord.DmLogChannelID != "" {
		if name, ok := allChannels[b.Cfg.Discord.DmLogChannelID]; ok {
			log.Infof("config: dm_log_channel_id %s → %s ✓", b.Cfg.Discord.DmLogChannelID, name)
		} else {
			log.Warnf("config: dm_log_channel_id %s — NOT FOUND in any guild", b.Cfg.Discord.DmLogChannelID)
		}
	}

	// Validate user_role IDs
	for _, roleID := range b.Cfg.Discord.UserRole {
		if name, ok := allRoles[roleID]; ok {
			log.Infof("config: discord.user_role %s → %s ✓", roleID, name)
		} else {
			log.Warnf("config: discord.user_role %s — NOT FOUND in any guild", roleID)
		}
	}

	// Validate role_subscriptions
	for _, sub := range b.Cfg.Discord.RoleSubscriptions {
		if _, ok := presentGuilds[sub.Guild]; !ok {
			log.Warnf("config: role_subscriptions guild %s — NOT FOUND", sub.Guild)
		}
		for desc, roleID := range sub.Roles {
			if name, ok := allRoles[roleID]; ok {
				log.Infof("config: role_subscriptions.roles %s (%s) → %s ✓", desc, roleID, name)
			} else {
				log.Warnf("config: role_subscriptions.roles %s (%s) — NOT FOUND in any guild", desc, roleID)
			}
		}
		for _, exSet := range sub.ExclusiveRoles {
			for desc, roleID := range exSet {
				if name, ok := allRoles[roleID]; ok {
					log.Infof("config: role_subscriptions.exclusive_roles %s (%s) → %s ✓", desc, roleID, name)
				} else {
					log.Warnf("config: role_subscriptions.exclusive_roles %s (%s) — NOT FOUND in any guild", desc, roleID)
				}
			}
		}
	}

	// Validate shame channel
	if b.Cfg.AlertLimits.ShameChannel != "" {
		if name, ok := allChannels[b.Cfg.AlertLimits.ShameChannel]; ok {
			log.Infof("config: alert_limits.shame_channel %s → %s ✓", b.Cfg.AlertLimits.ShameChannel, name)
		} else {
			log.Warnf("config: alert_limits.shame_channel %s — NOT FOUND in any guild", b.Cfg.AlertLimits.ShameChannel)
		}
	}

	// Validate community channels (area security)
	for _, comm := range b.Cfg.Area.Communities {
		for _, chID := range comm.Discord.Channels {
			if name, ok := allChannels[chID]; ok {
				log.Infof("config: community %s discord channel %s → %s ✓", comm.Name, chID, name)
			} else {
				log.Warnf("config: community %s discord channel %s — NOT FOUND in any guild", comm.Name, chID)
			}
		}
		for _, roleID := range comm.Discord.UserRole {
			if name, ok := allRoles[roleID]; ok {
				log.Infof("config: community %s user_role %s → %s ✓", comm.Name, roleID, name)
			} else {
				log.Warnf("config: community %s user_role %s — NOT FOUND in any guild", comm.Name, roleID)
			}
		}
	}

	// resolveUserOrRole describes a Discord ID as either a role name or a user name.
	resolveUserOrRole := func(id string) string {
		if name, ok := allRoles[id]; ok {
			return "role:" + name + " (" + id + ")"
		}
		// Try to fetch as a user
		if user, err := rc.User(id); err == nil {
			name := user.Username
			if user.GlobalName != "" {
				name = user.GlobalName
			}
			return name + " (" + id + ")"
		}
		return id
	}

	// Log admin list
	if len(b.Cfg.Discord.Admins) > 0 {
		var descs []string
		for _, id := range b.Cfg.Discord.Admins {
			descs = append(descs, resolveUserOrRole(id))
		}
		log.Infof("config: discord.admins: %s", strings.Join(descs, ", "))
	} else {
		log.Warnf("config: discord.admins is empty — no Discord admins configured")
	}

	// Log delegated admins (channel tracking)
	// The target can be a guild ID, category ID, or channel ID
	for target, admins := range b.Cfg.Discord.DelegatedAdministration.ChannelTracking {
		targetDesc := target
		if name, ok := presentGuilds[target]; ok {
			targetDesc = "guild:" + name + " (" + target + ")"
		} else if name, ok := allCategories[target]; ok {
			targetDesc = "category:" + name + " (" + target + ")"
		} else if name, ok := allChannels[target]; ok {
			targetDesc = "channel:" + name + " (" + target + ")"
		}
		var adminDescs []string
		for _, id := range admins {
			adminDescs = append(adminDescs, resolveUserOrRole(id))
		}
		log.Infof("config: discord.delegated_admins target %s → admins: %s", targetDesc, strings.Join(adminDescs, ", "))
	}

	// Log webhook admins
	for webhookName, admins := range b.Cfg.Discord.DelegatedAdministration.WebhookTracking {
		var adminDescs []string
		for _, id := range admins {
			adminDescs = append(adminDescs, resolveUserOrRole(id))
		}
		log.Infof("config: discord.webhook_admins webhook %q → admins: %s", webhookName, strings.Join(adminDescs, ", "))
	}

	// Log user tracking admins
	if len(b.Cfg.Discord.DelegatedAdministration.UserTracking) > 0 {
		var descs []string
		for _, id := range b.Cfg.Discord.DelegatedAdministration.UserTracking {
			descs = append(descs, resolveUserOrRole(id))
		}
		log.Infof("config: discord.user_tracking_admins: %s", strings.Join(descs, ", "))
	}
}

// Session returns the underlying discordgo session, or nil if the bot is not running.
// Used by API endpoints that need to make Discord REST calls.
func (b *Bot) Session() *discordgo.Session {
	return b.session
}

// SlashDispatcher returns the slash.Dispatcher when slash commands are
// enabled, or nil when disabled. Used by main.go to wire the BotDeps
// slash lifecycle closures without exposing the private field.
func (b *Bot) SlashDispatcher() *slash.Dispatcher {
	if b == nil {
		return nil
	}
	return b.slash
}

// PostAdminNotice sends a short operational message to the channel
// configured at [discord] admin_channel_id. No-op if the channel ID is
// empty or the bot isn't running. Used for events the operator should
// know about but doesn't need to be paged for: thread keep-alive 404s,
// auto-disabled channels after delivery failure, etc.
//
// Errors are logged and swallowed — admin notices are best-effort
// observability, not load-bearing.
func (b *Bot) PostAdminNotice(msg string) {
	chID := b.Cfg.Discord.AdminChannelID
	if chID == "" || b.rest == nil || msg == "" {
		return
	}
	if _, err := b.sendText(chID, msg); err != nil {
		log.Warnf("discord bot: post admin notice to %s: %v", chID, err)
	}
}

// PostAdminNoticeThrottled posts msg only if no notice with the same key
// was posted in the last ttl. Used for events that fire on a hot path
// (DTS render errors fire per webhook event) — the throttle keeps the
// admin channel readable without losing the first occurrence of a new
// problem. An empty key short-circuits to PostAdminNotice (no throttle).
//
// Throttle keys are kept in memory for the life of the process; the map
// is bounded by the cardinality of distinct keys (e.g. one per
// type|platform|language|template combination) so it stays small.
func (b *Bot) PostAdminNoticeThrottled(key, msg string, ttl time.Duration) {
	if key == "" {
		b.PostAdminNotice(msg)
		return
	}
	if b.Cfg.Discord.AdminChannelID == "" || b.rest == nil || msg == "" {
		return
	}
	b.adminThrottleMu.Lock()
	if b.adminThrottle == nil {
		b.adminThrottle = make(map[string]time.Time)
	}
	now := time.Now()
	if last, ok := b.adminThrottle[key]; ok && now.Sub(last) < ttl {
		b.adminThrottleMu.Unlock()
		return
	}
	b.adminThrottle[key] = now
	b.adminThrottleMu.Unlock()
	b.PostAdminNotice(msg)
}

// Close disconnects the Discord gateway and stops background goroutines.
// The REST client stays open so admin notices raised while the processor
// drains still reach Discord; CloseREST shuts it afterwards.
func (b *Bot) Close() {
	if b.stopCh != nil {
		close(b.stopCh)
	}
	if b.stopKeepAlive != nil {
		b.stopKeepAlive()
	}
	if b.session != nil {
		b.session.Close()
	}
}

// CloseREST shuts the disgo REST client, waiting up to 5s for requests in
// flight. Call it after the processor has drained its queues: admin notices
// raised during the drain still go out through this client after Close.
func (b *Bot) CloseREST() {
	if b == nil || b.rest == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.rest.Close(ctx)
}

func (b *Bot) onMessageCreate(s *discordgo.Session, m *discordgo.MessageCreate) {
	// discordgo still dispatches an event it failed to decode, so the
	// message can arrive empty (e.g. a component type it doesn't know).
	if m == nil || m.Message == nil || m.Author == nil ||
		s == nil || b.botUserID() == "" {
		return
	}
	// Ignore own messages
	if m.Author.ID == b.botUserID() {
		return
	}
	// Ignore other bots (unless admin)
	if m.Author.Bot && !bot.IsAdmin(b.Cfg, "discord", m.Author.ID) {
		return
	}

	// Helper: send a reply referencing the user's message
	reply := func(text string) {
		_, _ = b.sendMessage(m.ChannelID, discord.MessageCreate{
			Content:          text,
			MessageReference: replyReference(m.ID, m.ChannelID, m.GuildID),
		})
	}

	// Parse commands
	parsed := b.Parser.Parse(m.Content)
	if len(parsed) == 0 {
		// No prefix match — try NLP suggestion for DMs
		isDM := m.GuildID == ""
		if isDM && b.nlpParser != nil && b.Cfg.AI.SuggestOnDM {
			result := b.nlpParser.Parse(m.Content)
			prefix := b.Cfg.Discord.Prefix
			if prefix == "" {
				prefix = "!"
			}
			suggestion := commands.FormatNLPSuggestion(result, prefix)
			if suggestion != "" {
				reply(suggestion)
			}
		}
		return
	}

	isDM := m.GuildID == ""
	guildID := m.GuildID
	channelID := m.ChannelID

	// Log DMs to configured log channel
	if isDM && b.Cfg.Discord.DmLogChannelID != "" {
		logMsg := fmt.Sprintf("DM from %s (%s): %s", m.Author.Username, m.Author.ID, m.Content)
		sent, err := b.sendText(b.Cfg.Discord.DmLogChannelID, logMsg)
		if err == nil && sent != nil && b.Cfg.Discord.DmLogChannelDeletionTime > 0 {
			delay := time.Duration(b.Cfg.Discord.DmLogChannelDeletionTime) * time.Minute
			go func(channelID, messageID string) {
				time.Sleep(delay)
				_ = b.deleteMessage(channelID, messageID)
			}(b.Cfg.Discord.DmLogChannelID, disgoutil.IDString(sent.ID))
		}
	}

	// Look up user state
	userLang, profileNo, hasLocation, hasArea, isRegistered := bot.LookupUserStateFromStore(b.Humans, m.Author.ID, b.Cfg.General.Locale)
	isAdmin := bot.IsAdmin(b.Cfg, "discord", m.Author.ID)

	// User roles are lazily fetched on first need (avoids REST call for disabled/unrecognised commands).
	var userRoles []string
	rolesFetched := false
	fetchRoles := func() []string {
		if rolesFetched {
			return userRoles
		}
		rolesFetched = true
		if guildID != "" {
			// Channel context — use the message's current guild.
			// Gateway state cache first, REST fallback.
			if cached, ok := b.cachedMember(guildID, m.Author.ID); ok {
				userRoles = discordroles.MemberRoleIDs(guildID, cached)
			} else if member, err := b.newRolesClient().GuildMember(guildID, m.Author.ID); err == nil && member != nil {
				userRoles = discordroles.MemberRoleIDs(guildID, member.Roles)
			}
		} else if len(b.Cfg.Discord.Guilds) > 0 {
			// DM context — Discord doesn't tell us the user's guild
			// memberships from a DM, so we walk every configured guild
			// and union the user's roles across them. Mirrors
			// PoracleJS's getUserRoles DM branch; without this,
			// role-gated command_security silently blocks DM users who
			// have the right role but trigger the command from DM.
			if roleIDs, err := discordroles.GetUserRoleIDs(b.newRolesClient(), b.Cfg.Discord.Guilds, m.Author.ID); err == nil {
				userRoles = roleIDs
			}
		}
		return userRoles
	}

	// Determine target type
	targetType := bot.TypeDiscordUser
	if !isDM {
		targetType = bot.TypeDiscordChannel
	}

	// Get geofence data
	var spatialIndex *geofence.SpatialIndex
	var fences []geofence.Fence
	st := b.StateMgr.Get()
	if st != nil {
		spatialIndex = st.Geofence
		fences = st.Fences
	}

	tr := b.Translations.For(userLang)

	// Merge consecutive cmd.apply pipe groups back into single invocations.
	// The parser splits "!apply t1 | track pikachu" into separate ParsedCommands,
	// but apply needs all pipe groups at once.
	parsed = bot.MergeApplyGroups(parsed)

	for _, cmd := range parsed {
		// Check disabled commands
		if bot.IsCommandDisabled(b.Cfg.General.DisabledCommands, cmd.CommandKey) {
			continue
		}

		// Try Discord-specific commands first (require discordgo session directly)
		if b.handleDiscordCommand(s, m, cmd.CommandKey, cmd.Args, cmd.RawArgs, isDM) {
			continue
		}

		// Registration check — DM only. In a group/channel context, BuildTarget
		// runs the channel-level registration check and routes through that
		// path's "channel admins only" / "not registered, add with !channel add"
		// replies; firing this user-registration short-circuit in groups
		// would falsely tell every non-admin member "you are not registered."
		// Skipped for poracle (registration), poracle_test, and version commands.
		if isDM && !isRegistered && cmd.CommandKey != "cmd.poracle" && cmd.CommandKey != "cmd.version" {
			if msg := b.Cfg.Discord.UnregisteredUserMessage; msg != "" {
				reply(msg)
			} else {
				reply(tr.T("msg.not_registered"))
			}
			continue
		}

		if cmd.CommandKey == "" {
			if isDM {
				// Try NLP suggestion for unrecognised DM commands
				if b.nlpParser != nil && b.Cfg.AI.SuggestOnDM {
					result := b.nlpParser.Parse(m.Content)
					suggestion := commands.FormatNLPSuggestion(result, b.Cfg.Discord.Prefix)
					if suggestion != "" {
						reply(suggestion)
						continue
					}
				}
				if msg := b.Cfg.Discord.UnrecognisedCommandMessage; msg != "" {
					reply(msg)
				} else {
					reply(tr.Tf("msg.unknown", b.Cfg.Discord.Prefix+"help"))
				}
			}
			continue
		}

		handler := b.Registry.Lookup(cmd.CommandKey)
		if handler == nil {
			continue
		}

		// Check command security with user roles
		if !bot.CommandAllowed(b.Cfg, "discord", cmd.CommandKey, m.Author.ID, fetchRoles()) {
			_ = b.react(channelID, m.ID, "🙅")
			continue
		}

		// Wire shared BotDeps via the constructor so the dep surface stays
		// in lockstep with the slash dispatcher (and Telegram). Per-message
		// fields and Discord-specific overrides (PostRegister, AreaLogic
		// derived from the live state fences, geofence pointers) are layered
		// on top.
		ctx := bot.NewCommandContext(&b.BotDeps)
		ctx.UserID = m.Author.ID
		ctx.UserName = m.Author.Username
		ctx.Platform = "discord"
		ctx.ChannelID = channelID
		ctx.GuildID = guildID
		ctx.IsDM = isDM
		ctx.IsAdmin = isAdmin
		ctx.Language = userLang
		ctx.ProfileNo = profileNo
		ctx.HasLocation = hasLocation
		ctx.HasArea = hasArea
		ctx.TargetID = m.Author.ID
		ctx.TargetName = m.Author.Username
		ctx.TargetType = targetType
		ctx.AreaLogic = bot.NewAreaLogic(fences, b.Cfg)
		ctx.Geofence = spatialIndex
		ctx.Fences = fences
		ctx.PostRegister = b.postRegisterHook()

		// Populate delegated admin permissions + the role list itself so
		// commands needing role-aware feature checks (pvp, specificgym)
		// can read it without re-fetching.
		roles := fetchRoles()
		ctx.UserRoles = roles
		ctx.Permissions.ChannelTracking = bot.CalculateChannelPermissions(
			b.Cfg, m.Author.ID, roles, channelID, guildID, channelAncestors(b, channelID)...)
		ctx.Permissions.UserTracking = bot.CanTrackUsers(b.Cfg, "discord", m.Author.ID, roles)

		// Set language hint from available_languages (e.g. !dasporacle → "de")
		ctx.SetLanguageHint(cmd.LanguageHint)

		// Handle target override.
		// !poracle skips BuildTarget — it's a registration command that always
		// targets the sender and has its own channel validation internally.
		var remainingArgs []string
		if cmd.CommandKey == "cmd.poracle" {
			remainingArgs = cmd.Args
		} else {
			target, args, err := bot.BuildTarget(ctx, cmd.Args)
			if err != nil {
				_ = b.react(channelID, m.ID, "🙅")
				reply(bot.LocalizeTargetError(tr, err))
				continue
			}
			remainingArgs = args
			if target != nil {
				ctx.TargetID = target.ID
				ctx.TargetName = target.Name
				ctx.TargetType = target.Type
				if target.Language != "" {
					ctx.Language = target.Language
				}
				ctx.ProfileNo = target.ProfileNo
				ctx.HasLocation = target.HasLocation
				ctx.HasArea = target.HasArea
				if target.ExecutionMessage != "" {
					reply(target.ExecutionMessage)
				}
			}
		}

		replies := bot.RunLocked(handler, ctx, remainingArgs)
		replies = bot.ApplyMaintenanceSuffix(replies, b.Dispatcher, tr.T("cmd.maintenance.active_suffix"))
		b.sendReplies(s, m, replies)
	}
}

// handleDiscordCommand dispatches Discord-specific commands that require the
// discordgo session directly. Returns true if the command was handled.
func (b *Bot) handleDiscordCommand(s *discordgo.Session, m *discordgo.MessageCreate, cmdKey string, args, rawArgs []string, isDM bool) bool {
	switch cmdKey {
	case "cmd.channel":
		b.handleChannel(s, m, args)
		return true
	case "cmd.poracle_clean":
		b.handleClean(m)
		return true
	case "cmd.poracle_id":
		b.handleIDExport(m, args)
		return true
	case "cmd.webhook":
		b.handleWebhook(s, m, args)
		return true
	case "cmd.role":
		b.handleRole(s, m, args)
		return true
	case "cmd.poracle_emoji":
		b.handleEmoji(s, m, args)
		return true
	case "cmd.autocreate":
		b.handleAutocreate(s, m, args, rawArgs)
		return true
	default:
		return false
	}
}

// sendReplies sends command replies for m. The session parameter is unused
// (replies go through the disgo REST client); it stays until the gateway
// handlers move off discordgo.
func (b *Bot) sendReplies(_ *discordgo.Session, m *discordgo.MessageCreate, replies []bot.Reply) {
	// Reference the original message so responses show as replies.
	// Synthetic messages (e.g. autocreate command runs) have no ID —
	// nothing to react to or reference, and Discord rejects a
	// message_reference with an empty message_id, so plain sends only.
	var ref *discord.MessageReference
	if m.ID != "" {
		ref = replyReference(m.ID, m.ChannelID, m.GuildID)
	}

	for _, reply := range replies {
		// React
		if reply.React != "" && m.ID != "" {
			_ = b.react(m.ChannelID, m.ID, reply.React)
		}

		targetChannel := m.ChannelID
		isDM := reply.IsDM && m.GuildID != ""
		if isDM {
			chID, err := b.dmChannelID(m.Author.ID)
			if err != nil {
				log.Warnf("discord bot: create DM channel: %v", err)
				continue
			}
			targetChannel = chID
		}

		// Use message reference when replying in the same channel.
		// For DM replies redirected from guild, don't reference the guild message.
		msgRef := ref
		if targetChannel != m.ChannelID {
			msgRef = nil
		}

		// File attachment
		if reply.Attachment != nil {
			msgSend := discord.MessageCreate{
				Content:          reply.Text,
				MessageReference: msgRef,
				Files: []*discord.File{{
					Name:   reply.Attachment.Filename,
					Reader: bytes.NewReader(reply.Attachment.Content),
				}},
			}
			if _, err := b.sendMessage(targetChannel, msgSend); err != nil {
				log.Warnf("discord bot: send attachment: %v", err)
			}
			continue
		}

		// Text message (skip if ImageURL is set — text goes in the embed instead)
		if reply.Text != "" && reply.ImageURL == "" {
			messages := bot.SplitMessage(reply.Text, 2000)
			for i, msg := range messages {
				msgSend := discord.MessageCreate{Content: msg}
				if i == 0 && msgRef != nil {
					msgSend.MessageReference = msgRef
				}
				if _, err := b.sendMessage(targetChannel, msgSend); err != nil {
					log.Warnf("discord bot: send reply: %v", err)
				}
			}
		}

		// Embed — the JSON is a full Discord message structure:
		// {"content": "...", "embed": {...}, "embeds": [{...}]}
		if len(reply.Embed) > 0 {
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(reply.Embed, &raw); err != nil {
				log.Warnf("discord bot: parse embed JSON: %v", err)
			} else {
				msg := discord.MessageCreate{}

				// Content
				if c, ok := raw["content"]; ok {
					var content string
					json.Unmarshal(c, &content)
					msg.Content = content
				}

				// Embed (singular) → embeds array. The JSON is decoded
				// into discordgo's embed shape (a string timestamp) and
				// converted, so decoding behaves as before.
				if e, ok := raw["embed"]; ok {
					var embed discordgo.MessageEmbed
					if json.Unmarshal(e, &embed) == nil {
						msg.Embeds = []discord.Embed{embedFromDiscordgo(&embed)}
					}
				}

				// Embeds (plural)
				if e, ok := raw["embeds"]; ok {
					var embeds []*discordgo.MessageEmbed
					if json.Unmarshal(e, &embeds) == nil {
						msg.Embeds = embedsFromDiscordgo(embeds)
					}
				}

				if msg.Content != "" || len(msg.Embeds) > 0 {
					msg.MessageReference = msgRef
					if _, err := b.sendMessage(targetChannel, msg); err != nil {
						log.Warnf("discord bot: send embed: %v", err)
					}
				}
			}
		}

		// Image — download and upload as attachment so localhost tileserver URLs work
		if reply.ImageURL != "" {
			imageData, err := delivery.DownloadImage(http.DefaultClient, reply.ImageURL)
			if err == nil {
				embed := discord.Embed{
					Image: &discord.EmbedResource{URL: "attachment://map.png"},
				}
				if reply.Text != "" {
					embed.Description = reply.Text
				}
				msg := discord.MessageCreate{
					Embeds: []discord.Embed{embed},
					Files: []*discord.File{{
						Name:   "map.png",
						Reader: bytes.NewReader(imageData),
					}},
				}
				if _, err := b.sendMessage(targetChannel, msg); err != nil {
					log.Warnf("discord bot: send image: %v", err)
				}
			} else {
				log.Warnf("discord bot: download image %s: %v", reply.ImageURL, err)
				// Fallback: send as embed URL (works if tileserver is public)
				embed := discord.Embed{
					Image: &discord.EmbedResource{URL: reply.ImageURL},
				}
				if reply.Text != "" {
					embed.Description = reply.Text
				}
				if _, err := b.sendMessage(targetChannel, discord.MessageCreate{Embeds: []discord.Embed{embed}}); err != nil {
					log.Warnf("discord bot: send image embed: %v", err)
				}
			}
		}
	}
}

// onGuildMemberUpdate is called when a guild member's roles change.
func (b *Bot) onGuildMemberUpdate(s *discordgo.Session, m *discordgo.GuildMemberUpdate) {
	if b.reconciliation == nil || !b.Cfg.Discord.CheckRole {
		return
	}
	if m.User == nil {
		return
	}
	go b.reconciliation.ReconcileSingleUser(m.User.ID, b.Cfg.Reconciliation.Discord.RemoveInvalidUsers)
}

// onGuildMemberRemove is called when a member leaves a guild.
func (b *Bot) onGuildMemberRemove(s *discordgo.Session, m *discordgo.GuildMemberRemove) {
	if b.reconciliation == nil || !b.Cfg.Discord.CheckRole {
		return
	}
	if m.User == nil {
		return
	}
	go b.reconciliation.ReconcileSingleUser(m.User.ID, b.Cfg.Reconciliation.Discord.RemoveInvalidUsers)
}

// onThreadDelete is called when a Discord thread is deleted (separate
// gateway event from CHANNEL_DELETE). If the thread was registered as a
// Poracle target, mark its humans row admin-disabled so the matcher /
// dispatcher stop targeting it, and post an admin notice.
func (b *Bot) onThreadDelete(s *discordgo.Session, ev *discordgo.ThreadDelete) {
	if ev == nil || ev.Channel == nil {
		return
	}
	res, err := b.DB.Exec(
		`UPDATE humans SET admin_disable = 1, disabled_date = NOW() WHERE id = ? AND type = 'discord:thread'`,
		ev.ID)
	if err != nil {
		log.Warnf("discord bot: disable deleted thread %s: %v", ev.ID, err)
		return
	}
	if rows, _ := res.RowsAffected(); rows > 0 {
		b.PostAdminNotice(fmt.Sprintf(
			":wastebasket: Discord thread `%s` (`%s`) was deleted — auto-disabled the registered tracking row.",
			ev.Name, ev.ID,
		))
	}
}

// onChannelDelete is called when a Discord channel is deleted.
// If the channel was registered as a tracking target, disable it. Posts
// an admin notice so the operator knows a registered channel just
// vanished and needs cleanup attention.
func (b *Bot) onChannelDelete(s *discordgo.Session, ch *discordgo.ChannelDelete) {
	if ch == nil {
		return
	}
	res, err := b.DB.Exec(
		`UPDATE humans SET admin_disable = 1, disabled_date = NOW() WHERE id = ? AND type = 'discord:channel'`,
		ch.ID)
	if err != nil {
		log.Warnf("discord bot: disable deleted channel %s: %v", ch.ID, err)
		return
	}
	if rows, _ := res.RowsAffected(); rows > 0 {
		b.PostAdminNotice(fmt.Sprintf(
			":wastebasket: Discord channel `%s` (`%s`) was deleted — auto-disabled the registered tracking row.",
			ch.Name, ch.ID,
		))
	}
}

// reconciliationLoop runs periodic reconciliation at the configured interval.
func (b *Bot) reconciliationLoop() {
	interval := time.Duration(b.Cfg.Discord.CheckRoleInterval) * time.Hour
	if interval <= 0 {
		interval = 6 * time.Hour
	}

	// Run once at startup after a short delay to let the gateway settle.
	select {
	case <-b.stopCh:
		return
	case <-time.After(30 * time.Second):
	}
	b.runReconciliation()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-b.stopCh:
			return
		case <-ticker.C:
			b.runReconciliation()
		}
	}
}

// runReconciliation executes a full reconciliation cycle.
func (b *Bot) runReconciliation() {
	rcfg := b.Cfg.Reconciliation.Discord
	b.reconciliation.SyncDiscordRole(rcfg.RegisterNewUsers, rcfg.UpdateUserNames, rcfg.RemoveInvalidUsers)
	b.reconciliation.SyncDiscordChannels(rcfg.UpdateChannelNames, rcfg.UpdateChannelNotes, rcfg.UnregisterMissingChannels)
}

// postRegisterHook returns the bot.CommandContext.PostRegister callback,
// or nil if reconciliation isn't configured. Invoked by !poracle after a
// successful registration so the new user's community_membership /
// area_restriction get populated from current Discord roles immediately.
// removeInvalidUsers is forced to false: the user we just created can't
// be missing a role we haven't checked yet.
func (b *Bot) postRegisterHook() func(string) {
	if b.reconciliation == nil {
		return nil
	}
	r := b.reconciliation
	return func(userID string) {
		go r.ReconcileSingleUser(userID, false)
	}
}

// ReconcileUserNow immediately re-evaluates one Discord user's role membership
// and community/area-security state, without waiting for the periodic timer.
// It is the public entrypoint for the !poracle-admin reconcile user <id> subcommand.
//
// removeInvalidUsers mirrors the operator's [reconciliation.discord] remove_invalid_users
// config flag so on-demand behaviour is consistent with the periodic sync.
//
// Returns ErrReconciliationDisabled if reconciliation is not configured.
func (b *Bot) ReconcileUserNow(userID string) error {
	if b.reconciliation == nil {
		return ErrReconciliationDisabled
	}
	b.reconciliation.ReconcileSingleUser(userID, b.Cfg.Reconciliation.Discord.RemoveInvalidUsers)
	return nil
}

// RunReconciliationNow triggers a full Discord reconciliation cycle synchronously.
// It is the public entrypoint for the !poracle-admin reconcile full subcommand.
// Returns ErrReconciliationDisabled if reconciliation is not configured.
func (b *Bot) RunReconciliationNow() error {
	if b.reconciliation == nil {
		return ErrReconciliationDisabled
	}
	b.runReconciliation()
	return nil
}

// ErrReconciliationDisabled is returned by ReconcileUserNow when Discord
// reconciliation has not been configured (check_role = false or no session).
// It is an alias for reconcile.ErrDisabled — both sentinels are the same value.
var ErrReconciliationDisabled = reconcilesentinel.ErrDisabled
