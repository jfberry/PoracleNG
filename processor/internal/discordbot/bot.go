// Package discordbot runs a Discord bot using disgo for gateway events.
// It receives messages, parses commands, executes them via the bot framework,
// and sends replies back to the channel or DM.
package discordbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/disgoorg/disgo"
	disgobot "github.com/disgoorg/disgo/bot"
	"github.com/disgoorg/disgo/cache"
	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/gateway"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor"
	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/bot/commands"
	"github.com/pokemon/poracleng/processor/internal/delivery"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	reconcilesentinel "github.com/pokemon/poracleng/processor/internal/discordbot/reconcile"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
	"github.com/pokemon/poracleng/processor/internal/geofence"
	"github.com/pokemon/poracleng/processor/internal/humanlock"
	"github.com/pokemon/poracleng/processor/internal/nlp"
	"github.com/pokemon/poracleng/processor/internal/store"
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
	client         *disgobot.Client // gateway client; nil until the first connection attempt builds it
	rest           rest.Rest        // REST client, shared with client; outlives the gateway (see CloseREST)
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

	// readyCh closes (once, via readyOnce) when the first READY has been
	// applied to the gateway cache. See onReady.
	readyCh   chan struct{}
	readyOnce sync.Once

	// connect opens the gateway, building the client on first use. Set by
	// New; the startup loop and the reconnect loop both call it.
	connect func(ctx context.Context) error

	// lifeCtx ends when Close begins (lifeCancel), stopping a reconnect
	// loop before the gateway is closed.
	lifeCtx    context.Context
	lifeCancel context.CancelFunc

	// reconnecting is set while a reconnect loop runs, so a second
	// permanent stop never starts another one; that stop sets
	// reconnectPending instead, and the loop connects again. Guarded by
	// reconnectMu.
	reconnectMu         sync.Mutex
	reconnecting        bool
	reconnectPending    bool
	reconnectPendingErr error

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

// restUserAgent is the User-Agent on every REST request, in the format
// Discord asks bots to use. newRESTClient builds the client itself, so
// disgo's bot config (which would set its own) never runs.
var restUserAgent = "DiscordBot (https://github.com/jfberry/PoracleNG, " + processor.Version + ")"

// newRESTClient builds the disgo REST client. It performs no I/O. Its
// transport retries a 502 on idempotent requests (retry502Transport); the
// 20s timeout is disgo's default.
func newRESTClient(token string) rest.Rest {
	httpClient := &http.Client{
		Timeout:   20 * time.Second,
		Transport: newRetry502Transport(http.DefaultTransport),
	}
	return rest.New(rest.NewClient(token,
		rest.WithLogger(disgoutil.NewSlogLogger()),
		rest.WithHTTPClient(httpClient),
		rest.WithUserAgent(restUserAgent)))
}

// gatewayIntents are the gateway intents the bot asks for. GUILDS was added
// with the disgo port: it brings GUILD_CREATE (guild names, channels and
// threads into the cache) and the channel/thread delete events.
var gatewayIntents = []gateway.Intents{
	gateway.IntentGuilds,
	gateway.IntentGuildMessages,
	gateway.IntentDirectMessages,
	gateway.IntentGuildMembers,
	gateway.IntentMessageContent,
	gateway.IntentGuildMessageReactions,
}

// gatewayCacheFlags are the caches the gateway keeps: guilds, guild channels
// (threads are guild channels in disgo's channel cache) and members.
const gatewayCacheFlags = cache.FlagGuilds | cache.FlagChannels | cache.FlagMembers

// gatewayConfigOpts is the gateway configuration New uses. A non-empty
// activity is sent in IDENTIFY (online, "Playing <activity>"), so every
// session shows it, including one identified afresh after a failed resume.
func gatewayConfigOpts(activity string) []gateway.ConfigOpt {
	opts := []gateway.ConfigOpt{gateway.WithIntents(gatewayIntents...)}
	if activity != "" {
		opts = append(opts, gateway.WithPresenceOpts(
			gateway.WithOnlineStatus(discord.OnlineStatusOnline),
			gateway.WithPlayingActivity(activity)))
	}
	return opts
}

// readyTimeout bounds how long New waits for READY to reach the cache after
// the gateway opens.
var readyTimeout = 30 * time.Second

// clientBuildError marks a failure to build the disgo client (bad token
// format, or the /gateway lookup failing) as opposed to a failure to connect.
type clientBuildError struct{ err error }

func (e *clientBuildError) Error() string { return "build Discord client: " + e.err.Error() }
func (e *clientBuildError) Unwrap() error { return e.err }

// newGatewayClient builds the disgo client for the gateway. It shares b.rest
// so every REST call goes through one client and one set of rate limits.
// Events are dispatched asynchronously, one goroutine per listener call as
// discordgo did, so a slow command never stalls the gateway read loop (and
// with it heartbeat ACKs and the 3-second interaction deadline). Every
// listener goes through recoverHandler.
func (b *Bot) newGatewayClient(token, activity string) (*disgobot.Client, error) {
	return disgo.New(token,
		disgobot.WithLogger(disgoutil.NewSlogLogger()),
		disgobot.WithRestClient(b.rest),
		disgobot.WithRest(b.rest),
		disgobot.WithGatewayConfigOpts(gatewayConfigOpts(activity)...),
		disgobot.WithCacheConfigOpts(cache.WithCaches(gatewayCacheFlags)),
		disgobot.WithEventManagerConfigOpts(disgobot.WithAsyncEventsEnabled()),
		disgobot.WithGatewayCloseHandler(b.onGatewayClosed),
		disgobot.WithEventListenerFunc(recoverHandler("READY", b.onReady)),
		disgobot.WithEventListenerFunc(recoverHandler("MESSAGE_CREATE", b.onMessageCreate)),
		disgobot.WithEventListenerFunc(recoverHandler("GUILD_MEMBER_UPDATE", b.onGuildMemberUpdate)),
		disgobot.WithEventListenerFunc(recoverHandler("GUILD_MEMBER_REMOVE", b.onGuildMemberRemove)),
		disgobot.WithEventListenerFunc(recoverHandler("CHANNEL_DELETE", b.onChannelDelete)),
		disgobot.WithEventListenerFunc(recoverHandler("THREAD_DELETE", b.onThreadDelete)),
		disgobot.WithEventListenerFunc(recoverHandler("INTERACTION_CREATE", b.onApplicationCommand)),
		disgobot.WithEventListenerFunc(recoverHandler("INTERACTION_CREATE", b.onAutocomplete)),
		disgobot.WithEventListenerFunc(recoverHandler("INTERACTION_CREATE", b.onComponentInteraction)),
	)
}

// onReady releases the READY barrier. disgo's READY handler stores the self
// user and the unready guilds in the cache before it dispatches events.Ready,
// so once this runs the cache holds them. Later READYs (re-identify after a
// failed resume) only clear the members below.
//
// A READY starts a fresh session, and disgo's GUILD_CREATE adds members
// without dropping the old ones, so roles revoked while disconnected would
// stay cached. The members of every guild READY lists are dropped. Events
// are dispatched asynchronously, so this can run after a guild's
// GUILD_CREATE has re-added a few members; dropping those too costs only a
// cache miss (REST fallback), never a stale role.
func (b *Bot) onReady(e *events.Ready) {
	if c := b.caches(); c != nil && e != nil {
		for _, g := range e.Guilds {
			c.RemoveMembersByGuildID(g.ID)
		}
	}
	b.readyOnce.Do(func() {
		if b.readyCh != nil {
			close(b.readyCh)
		}
	})
}

// awaitReady waits for onReady, ctx's end, or timeout. It returns false when
// READY hasn't been seen, with a warning only on the timeout.
func (b *Bot) awaitReady(ctx context.Context, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-b.readyCh:
		return true
	case <-ctx.Done():
		// Shutting down during startup: nothing to warn about.
		return false
	case <-timer.C:
	}
	log.Warnf("Discord bot: READY not received within %s of connecting; continuing without the bot identity and guild list", timeout)
	return false
}

// startupIdentity waits for the READY barrier and then reads the slash
// application ID (from the token) and the bot's username (from the cache).
func (b *Bot) startupIdentity(ctx context.Context, timeout time.Duration) (appID, name string) {
	b.awaitReady(ctx, timeout)
	if b.client != nil && b.client.ApplicationID != 0 {
		appID = disgoutil.IDString(b.client.ApplicationID)
	}
	return appID, b.botUserName()
}

// onGatewayClosed runs when the gateway stops for good: disgo reconnects and
// resumes on its own, and gives up only on a close code Discord marks as not
// reconnectable (bad token, disallowed intents, ...) or a payload it cannot
// decode. discordgo kept retrying, so unless the bot is shutting down this
// posts an admin notice and runs the connect loop again (retryUntilConnected,
// with backoff) until it connects or Close begins.
//
// Only one reconnect loop runs at a time. A stop while one runs is recorded
// as pending, and the loop checks it under the same lock before it ends, so
// a stop just after a successful reconnect is never lost.
func (b *Bot) onGatewayClosed(_ gateway.Gateway, err error) {
	if b.shuttingDown() || b.connect == nil {
		return
	}
	b.reconnectMu.Lock()
	if b.reconnecting {
		b.reconnectPending = true
		b.reconnectPendingErr = err
		b.reconnectMu.Unlock()
		log.Warnf("Discord gateway closed (%v) while a reconnect is running; it will connect again", err)
		return
	}
	b.reconnecting = true
	b.reconnectMu.Unlock()

	// Close may have begun since the check above: no notice, no loop.
	if b.shuttingDown() {
		b.endReconnect()
		return
	}
	log.Errorf("Discord gateway closed and will not reconnect on its own: %v — retrying with backoff until it connects", err)
	b.postGatewayStopNotice(err)
	go b.reconnectLoop(err)
}

// postGatewayStopNotice tells the admin channel the gateway stopped for good
// and is being reconnected.
func (b *Bot) postGatewayStopNotice(err error) {
	if b.shuttingDown() {
		return
	}
	b.PostAdminNotice(fmt.Sprintf(
		":warning: The Discord gateway stopped (%s). Commands, buttons and member-event reconciliation are paused (the periodic role sync keeps running over REST); reconnecting with backoff (%s, up to %s between attempts).",
		gatewayStopReason(err), reconnectBackoff(0, err), reconnectMaxInterval))
}

// endReconnect clears the reconnect state.
func (b *Bot) endReconnect() {
	b.reconnectMu.Lock()
	b.reconnecting = false
	b.reconnectPending = false
	b.reconnectPendingErr = nil
	b.reconnectMu.Unlock()
}

// reconnectRunning reports whether a reconnect loop is running.
func (b *Bot) reconnectRunning() bool {
	b.reconnectMu.Lock()
	defer b.reconnectMu.Unlock()
	return b.reconnecting
}

// reconnectLoop runs retryUntilConnected under the bot's lifetime, again for
// each stop that arrived while it ran, then posts a recovery notice.
func (b *Bot) reconnectLoop(stopErr error) {
	base := b.lifeCtx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	defer cancel()
	if b.stopCh != nil {
		go func() {
			select {
			case <-b.stopCh:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	for {
		if err := retryUntilConnected(ctx, stopErr, b.connect); err != nil {
			b.endReconnect()
			log.Infof("Discord gateway reconnect stopped: %v", err)
			return
		}
		// Posted while the loop still owns the reconnect, so it can never
		// follow the stop notice of a later loop.
		log.Info("Discord gateway reconnected")
		if !b.shuttingDown() {
			b.PostAdminNotice(":white_check_mark: The Discord gateway reconnected. Commands, buttons and member-event reconciliation are running again.")
		}
		b.reconnectMu.Lock()
		if !b.reconnectPending {
			b.reconnecting = false
			b.reconnectMu.Unlock()
			return
		}
		stopErr = b.reconnectPendingErr
		b.reconnectPending = false
		b.reconnectPendingErr = nil
		b.reconnectMu.Unlock()
		log.Errorf("Discord gateway stopped again: %v — retrying with backoff until it connects", stopErr)
		b.postGatewayStopNotice(stopErr)
	}
}

// gatewayStopReason describes why the gateway stopped: the close code and
// text, or the error.
func gatewayStopReason(err error) string {
	var closeErr *websocket.CloseError
	if errors.As(err, &closeErr) {
		if closeErr.Text != "" {
			return fmt.Sprintf("close code %d: %s", closeErr.Code, closeErr.Text)
		}
		return fmt.Sprintf("close code %d", closeErr.Code)
	}
	if err == nil {
		return "no error reported"
	}
	return err.Error()
}

// New creates and starts a Discord bot, retrying transient gateway failures until
// connected or ctx is cancelled. Returns the bot (for shutdown) or an error.
func New(ctx context.Context, cfg Config) (*Bot, error) {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	b := &Bot{
		lifeCtx:       lifeCtx,
		lifeCancel:    lifeCancel,
		BotDeps:       cfg.BotDeps,
		readyCh:       make(chan struct{}),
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

	// Construct the slash dispatcher when enabled. Attach binds it to the
	// REST client and shared deps; the bulk overwrite happens after the
	// gateway opens so we have an appID to push under. When disabled,
	// b.slash stays nil and the interaction listeners skip the
	// command/autocomplete branches.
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
		b.slash.Attach(b.newRolesClient(), b.rest, &b.BotDeps, b.Registry, b.Translations, b.Cfg)
	} else {
		log.Info("slash: dispatcher disabled ([discord.slash_commands] enabled=false)")
	}

	// Everything the gateway listeners read is set before the gateway opens:
	// they run on their own goroutines from the first event on.
	b.initReconciliation(cfg)

	// The client is built inside the retried step: building it looks up the
	// gateway URL over REST, which fails like a connection does while the
	// network is down.
	b.connect = func(ctx context.Context) error {
		if b.client == nil {
			client, err := b.newGatewayClient(cfg.Token, cfg.Cfg.Discord.Activity)
			if err != nil {
				return &clientBuildError{err: err}
			}
			b.adoptClient(client)
		}
		return b.client.OpenGateway(ctx)
	}
	if err := openWithRetry(ctx, func() error { return b.connect(ctx) }); err != nil {
		lifeCancel()
		b.closeGateway()
		b.CloseREST()
		return nil, err
	}

	// OpenGateway returns as soon as the gateway sees READY, before the
	// cache has it: wait for it so the bot identity and the guild list are
	// there.
	appID, botName := b.startupIdentity(ctx, readyTimeout)
	log.Infof("Discord bot connected as %s", botName)

	// Slash sync. The application ID comes from the token, so it doesn't
	// depend on READY; adoptClient handed it to the dispatcher before the
	// gateway opened. The push runs unconditionally — SyncCommands is
	// idempotent via a fingerprint cache, so a no-op startup costs only a
	// cache read and a log line. To turn slash off entirely set
	// [discord.slash_commands] enabled=false (above gates the dispatcher
	// itself out).
	if b.slash != nil && appID != "" {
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

	// The activity/status is sent in IDENTIFY (gatewayConfigOpts).

	// Log guild presence and validate config
	b.logGuildPresence()

	if b.reconciliation != nil {
		go b.reconciliationLoop()
	}

	b.stopKeepAlive = startThreadKeepAlive(b, keepAliveTickerDuration(cfg.Cfg.Discord.ThreadKeepAliveIntervalHours))

	return b, nil
}

// initReconciliation builds the reconciler when check_role is enabled. New
// calls it before the gateway opens, because the member-event listeners read
// b.reconciliation; the periodic loop starts only once the gateway is open.
func (b *Bot) initReconciliation(cfg Config) {
	if cfg.Cfg.Discord.CheckRole && cfg.DTS != nil {
		b.reconciliation = NewReconciliation(b.rest, cfg.Humans, cfg.Cfg, cfg.Translations, cfg.DTS, b.StateMgr)
	}
}

// adoptClient stores a freshly built gateway client and hands its
// application ID (decoded from the token, so known before the gateway opens)
// to the slash dispatcher. It runs before OpenGateway so the interaction
// listeners never race these writes.
func (b *Bot) adoptClient(client *disgobot.Client) {
	b.client = client
	if b.slash != nil && client != nil && client.ApplicationID != 0 {
		b.slash.SetAppID(disgoutil.IDString(client.ApplicationID))
	}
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
		// GUILDS fills the cache with guild names; a guild that hasn't
		// arrived yet is fetched over REST.
		guildName := gID
		if name, err := discordroles.GuildName(rc, gID); err == nil {
			guildName = name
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
	if b.lifeCancel != nil {
		b.lifeCancel()
	}
	b.reconciliation.Stop()
	if b.stopKeepAlive != nil {
		b.stopKeepAlive()
	}
	b.closeGateway()
}

// shuttingDown reports whether Close has begun.
func (b *Bot) shuttingDown() bool {
	if b.stopCh == nil {
		return false
	}
	select {
	case <-b.stopCh:
		return true
	default:
		return false
	}
}

// closeGateway closes only the gateway connection. bot.Client.Close would
// also close the REST client, which has to stay up until CloseREST.
func (b *Bot) closeGateway() {
	if b.client == nil || b.client.Gateway == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b.client.Gateway.Close(ctx)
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

func (b *Bot) onMessageCreate(e *events.MessageCreate) {
	b.handleMessage(messageFromEvent(e))
}

// handleMessage runs the text-command path for one incoming message.
func (b *Bot) handleMessage(m *message) {
	// Ignore an empty message, and everything before READY (we can't yet
	// tell our own messages apart).
	if m == nil || m.Author == nil || m.Author.ID == "" || b.botUserID() == "" {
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
		if !rolesFetched {
			rolesFetched = true
			userRoles = b.messageRoles(m)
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

		// Try Discord-specific commands first (they call the Discord API directly)
		if b.handleDiscordCommand(m, cmd.CommandKey, cmd.Args, cmd.RawArgs, isDM) {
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
		b.sendReplies(m, replies)
	}
}

// messageRoles returns the role IDs (with the guild's @everyone role) the
// author of m holds, for command_security and delegated-admin checks.
func (b *Bot) messageRoles(m *message) []string {
	if m.GuildID != "" {
		// Channel context — use the message's current guild. The member on
		// the MESSAGE_CREATE is current; the gateway cache can hold roles
		// from before a reconnect, so it (then REST) is only the fallback
		// for a message without one.
		if m.HasMember {
			return discordroles.MemberRoleIDs(m.GuildID, m.MemberRoles)
		}
		if cached, ok := b.cachedMember(m.GuildID, m.Author.ID); ok {
			return discordroles.MemberRoleIDs(m.GuildID, cached)
		}
		if member, err := b.newRolesClient().GuildMember(m.GuildID, m.Author.ID); err == nil && member != nil {
			return discordroles.MemberRoleIDs(m.GuildID, member.Roles)
		}
		return nil
	}
	if len(b.Cfg.Discord.Guilds) > 0 {
		// DM context — Discord doesn't tell us the user's guild
		// memberships from a DM, so we walk every configured guild
		// and union the user's roles across them. Mirrors
		// PoracleJS's getUserRoles DM branch; without this,
		// role-gated command_security silently blocks DM users who
		// have the right role but trigger the command from DM.
		if roleIDs, err := discordroles.GetUserRoleIDs(b.newRolesClient(), b.Cfg.Discord.Guilds, m.Author.ID); err == nil {
			return roleIDs
		}
	}
	return nil
}

// handleDiscordCommand dispatches Discord-specific commands that call the
// Discord API directly. Returns true if the command was handled.
func (b *Bot) handleDiscordCommand(m *message, cmdKey string, args, rawArgs []string, isDM bool) bool {
	switch cmdKey {
	case "cmd.channel":
		b.handleChannel(m, args)
		return true
	case "cmd.poracle_clean":
		b.handleClean(m)
		return true
	case "cmd.poracle_id":
		b.handleIDExport(m, args)
		return true
	case "cmd.webhook":
		b.handleWebhook(m, args)
		return true
	case "cmd.role":
		b.handleRole(m, args)
		return true
	case "cmd.poracle_emoji":
		b.handleEmoji(m, args)
		return true
	case "cmd.autocreate":
		b.handleAutocreate(m, args, rawArgs)
		return true
	default:
		return false
	}
}

// sendReplies sends command replies for m through the disgo REST client.
func (b *Bot) sendReplies(m *message, replies []bot.Reply) {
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

				// Embed (singular) → embeds array. Each embed decodes with
				// the lenient JSON shape (a timestamp that isn't RFC 3339
				// drops only the timestamp).
				if e, ok := raw["embed"]; ok {
					if embed, ok := disgoutil.DecodeEmbed(e); ok {
						msg.Embeds = []discord.Embed{embed}
					}
				}

				// Embeds (plural)
				if e, ok := raw["embeds"]; ok {
					if embeds, ok := disgoutil.DecodeEmbeds(e); ok {
						msg.Embeds = embeds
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
func (b *Bot) onGuildMemberUpdate(e *events.GuildMemberUpdate) {
	if e == nil || e.GenericGuildMember == nil {
		return
	}
	b.reconcileMemberEvent(e.Member.User.ID)
}

// onGuildMemberRemove is called when a member leaves a guild.
func (b *Bot) onGuildMemberRemove(e *events.GuildMemberLeave) {
	if e == nil {
		return
	}
	b.reconcileMemberEvent(e.User.ID)
}

// reconcileMemberEvent re-checks one user after a member event.
func (b *Bot) reconcileMemberEvent(userID snowflake.ID) {
	if b.reconciliation == nil || !b.Cfg.Discord.CheckRole || userID == 0 || b.shuttingDown() {
		return
	}
	go b.reconciliation.ReconcileSingleUser(disgoutil.IDString(userID), b.Cfg.Reconciliation.Discord.RemoveInvalidUsers)
}

// onThreadDelete is called when a Discord thread is deleted (separate
// gateway event from CHANNEL_DELETE, delivered with the GUILDS intent). If
// the thread was registered as a Poracle target, mark its humans row
// admin-disabled so the matcher / dispatcher stop targeting it, and post an
// admin notice.
func (b *Bot) onThreadDelete(e *events.ThreadDelete) {
	if e == nil || e.GenericThread == nil || e.ThreadID == 0 {
		return
	}
	name := ""
	if e.Thread.ID() != 0 {
		name = e.Thread.Name()
	}
	disableDeletedTarget(b.Humans, b.ReloadFunc, b.PostAdminNotice, "discord:thread", "thread", disgoutil.IDString(e.ThreadID), name)
}

// onChannelDelete is called when a Discord channel is deleted (GUILDS
// intent). If the channel was registered as a tracking target, disable it.
// Posts an admin notice so the operator knows a registered channel just
// vanished and needs cleanup attention.
func (b *Bot) onChannelDelete(e *events.GuildChannelDelete) {
	if e == nil || e.GenericGuildChannel == nil || e.ChannelID == 0 {
		return
	}
	name := ""
	if e.Channel != nil {
		name = e.Channel.Name()
	}
	disableDeletedTarget(b.Humans, b.ReloadFunc, b.PostAdminNotice, "discord:channel", "channel", disgoutil.IDString(e.ChannelID), name)
}

// disableDeletedTarget admin-disables the humans row of a deleted channel or
// thread when it is registered with exactly humanType ("discord:channel" or
// "discord:thread"; never a user), as SyncDiscordChannels does: under the
// per-human lock and through the HumanStore. It then triggers the debounced
// state reload, so the matcher stops targeting the row, and posts an admin
// notice naming it.
func disableDeletedTarget(humans store.HumanStore, reload func(), notice func(string), humanType, kind, id, name string) {
	if humans == nil {
		return
	}
	disabled, err := func() (bool, error) {
		defer humanlock.Lock(id)()
		h, err := humans.GetLite(id)
		if err != nil || h == nil || h.Type != humanType {
			return false, err
		}
		return true, humans.SetAdminDisable(id, true)
	}()
	if err != nil {
		log.Warnf("discord bot: disable deleted %s %s: %v", kind, id, err)
		return
	}
	if !disabled {
		return
	}
	if reload != nil {
		reload()
	}
	if notice != nil {
		notice(fmt.Sprintf(
			":wastebasket: Discord %s `%s` (`%s`) was deleted — auto-disabled the registered tracking row.",
			kind, name, id,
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
// Returns ErrReconciliationDisabled if reconciliation is not configured, and
// an error when userID is not a snowflake (nothing is checked then).
func (b *Bot) ReconcileUserNow(userID string) error {
	if b.reconciliation == nil {
		return ErrReconciliationDisabled
	}
	if _, ok := disgoutil.ParseID(userID); !ok {
		return fmt.Errorf("%q is not a valid Discord user ID", userID)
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
