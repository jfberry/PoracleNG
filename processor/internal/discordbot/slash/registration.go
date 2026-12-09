package slash

import (
	"errors"
	"fmt"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

// commandsAPI is the subset of disgo's rest.Rest the registration code uses,
// extracted into an interface for testability. rest.Rest satisfies it.
type commandsAPI interface {
	// SetGlobalCommands / SetGuildCommands bulk-overwrite a scope's
	// command set.
	SetGlobalCommands(applicationID snowflake.ID, commandCreates []discord.ApplicationCommandCreate, opts ...rest.RequestOpt) ([]discord.ApplicationCommand, error)
	SetGuildCommands(applicationID snowflake.ID, guildID snowflake.ID, commandCreates []discord.ApplicationCommandCreate, opts ...rest.RequestOpt) ([]discord.ApplicationCommand, error)
	// GetGlobalCommands / GetGuildCommands read back what Discord
	// currently has registered, including the ids assigned to each command
	// (which the bulk-overwrite path discards). Used by ListRegistered.
	GetGlobalCommands(applicationID snowflake.ID, withLocalizations bool, opts ...rest.RequestOpt) ([]discord.ApplicationCommand, error)
	GetGuildCommands(applicationID snowflake.ID, guildID snowflake.ID, withLocalizations bool, opts ...rest.RequestOpt) ([]discord.ApplicationCommand, error)
}

// errNoCommandsAPI is returned when neither the test seam nor a REST client
// is available.
var errNoCommandsAPI = errors.New("slash: no Discord REST client attached")

// api returns the command-registration client: the test seam when set,
// otherwise the REST client from Attach. Returns nil when neither is set.
func (d *Dispatcher) api() commandsAPI {
	if d.commandsAPI != nil {
		return d.commandsAPI
	}
	if d.rest != nil {
		return d.rest
	}
	return nil
}

// parsedAppID parses the application id set by SetAppID. ok=false for "",
// "0", negatives and anything else that isn't a snowflake: registering under
// id 0 would be a request against the wrong application.
func (d *Dispatcher) parsedAppID() (snowflake.ID, bool) {
	return disgoutil.ParseID(d.appID)
}

// overwrite bulk-overwrites one scope: guildID 0 is global (disgoutil.ParseID
// never yields 0 for a real guild), anything else that guild.
func overwrite(api commandsAPI, appID, guildID snowflake.ID, cmds []discord.ApplicationCommandCreate) error {
	if cmds == nil {
		// Send [] rather than null so Discord clears the scope.
		cmds = []discord.ApplicationCommandCreate{}
	}
	if guildID == 0 {
		_, err := api.SetGlobalCommands(appID, cmds)
		return err
	}
	_, err := api.SetGuildCommands(appID, guildID, cmds)
	return err
}

// SyncCommands pushes the current command set to Discord. Idempotent via a
// fingerprint cache: when the hash of the intended command set matches what we
// last successfully pushed, the API call is skipped. ForceSync=true bypasses
// the cache.
//
// When d.cfg.CachePath is empty, the cache is disabled entirely (no read, no
// write) and every call pushes — this matches the test-default behavior where
// a Dispatcher is constructed without a CachePath. The wiring that defaults
// the path to config/.cache/slash-fingerprint.json lives in main.go.
//
// All decision branches log at Info so the operator can verify from the
// startup log what actually happened (pushed, skipped, or partial-failure).
func (d *Dispatcher) SyncCommands() error {
	intent := AllDefinitions(d.bundle, d.cfg.Enable)
	want := Fingerprint(intent)
	api := d.api()
	if api == nil {
		return errNoCommandsAPI
	}
	appID, ok := d.parsedAppID()
	if !ok {
		return d.invalidAppIDError("register slash commands")
	}

	useCache := d.cfg.CachePath != ""
	cache := &Cache{Path: d.cfg.CachePath, Guilds: map[string]CacheEntry{}}
	if useCache {
		if err := cache.Load(); err != nil {
			log.WithError(err).Warn("slash: failed to load fingerprint cache; pushing anyway")
		}
	}

	if d.cfg.Global {
		if useCache && cache.Global.Fingerprint == want && !d.cfg.ForceSync {
			log.Infof("slash: global sync skipped — fingerprint %s matches cache (%d commands)", want, len(intent))
			return nil
		}
		log.Infof("slash: pushing global command set — %d commands, fingerprint %s", len(intent), want)
		if err := overwrite(api, appID, 0, intent); err != nil {
			return fmt.Errorf("global slash sync: %w", err)
		}
		log.Infof("slash: global sync OK")
		if !useCache {
			return nil
		}
		cache.Global = CacheEntry{Fingerprint: want, SyncedAt: time.Now()}
		return cache.Save()
	}

	if len(d.cfg.Guilds) == 0 {
		log.Warn("slash: per-guild sync requested but no guilds configured — set [discord.slash_commands] guilds or register_globally=true")
		return nil
	}

	var lastErr error
	pushed := 0
	skipped := 0
	for _, gid := range d.cfg.Guilds {
		guildID, ok := disgoutil.ParseID(gid)
		if !ok {
			log.Warnf("slash: guild id %q is not a valid snowflake; skipping its slash command registration", gid)
			continue
		}
		if useCache && cache.Guilds[gid].Fingerprint == want && !d.cfg.ForceSync {
			skipped++
			continue
		}
		if err := overwrite(api, appID, guildID, intent); err != nil {
			lastErr = fmt.Errorf("guild %s slash sync: %w", gid, err)
			log.WithError(err).Warnf("slash: guild %s sync failed; continuing", gid)
			continue
		}
		log.Infof("slash: guild %s sync OK — %d commands, fingerprint %s", gid, len(intent), want)
		pushed++
		if useCache {
			cache.Guilds[gid] = CacheEntry{Fingerprint: want, SyncedAt: time.Now()}
		}
	}
	if skipped > 0 && pushed == 0 {
		log.Infof("slash: all %d guild(s) up-to-date, fingerprint %s — nothing pushed", skipped, want)
	} else if skipped > 0 {
		log.Infof("slash: %d guild(s) up-to-date, %d pushed", skipped, pushed)
	}
	if useCache && pushed > 0 {
		if err := cache.Save(); err != nil {
			log.WithError(err).Warn("slash: failed to save fingerprint cache")
		}
	}
	return lastErr
}

// ClearGlobalCommands issues an empty bulk-overwrite against the global
// application commands, removing every globally-registered slash command.
// Used by the -clear-global-slash-commands flag to clean up after switching
// from register_globally=true to per-guild registration — the stale global
// registrations would otherwise sit alongside the new guild ones and Discord
// would show duplicates.
//
// Also clears the cached global fingerprint so the next SyncCommands push is
// not short-circuited by a stale cache hit.
func (d *Dispatcher) ClearGlobalCommands() error {
	api := d.api()
	if api == nil {
		return errNoCommandsAPI
	}
	appID, ok := d.parsedAppID()
	if !ok {
		return d.invalidAppIDError("clear global slash commands")
	}
	log.Info("slash: clearing all globally-registered slash commands")
	if err := overwrite(api, appID, 0, nil); err != nil {
		return fmt.Errorf("clear global slash commands: %w", err)
	}
	log.Info("slash: global commands cleared")
	if d.cfg.CachePath != "" {
		cache := &Cache{Path: d.cfg.CachePath, Guilds: map[string]CacheEntry{}}
		_ = cache.Load()
		cache.Global = CacheEntry{}
		if err := cache.Save(); err != nil {
			log.WithError(err).Warn("slash: failed to update fingerprint cache after global clear")
		}
	}
	return nil
}

// ClearGuildCommands issues an empty bulk-overwrite against each guild
// in d.cfg.Guilds. Use after switching from register_globally=false to
// true so the per-guild registrations are removed instead of duplicating
// the global set Discord receives next.
func (d *Dispatcher) ClearGuildCommands() error {
	api := d.api()
	if api == nil {
		return errNoCommandsAPI
	}
	appID, ok := d.parsedAppID()
	if !ok {
		return d.invalidAppIDError("clear guild slash commands")
	}
	if len(d.cfg.Guilds) == 0 {
		log.Warn("slash: clear guild requested but no guilds configured")
		return nil
	}
	var lastErr error
	cache := &Cache{Path: d.cfg.CachePath, Guilds: map[string]CacheEntry{}}
	useCache := d.cfg.CachePath != ""
	if useCache {
		_ = cache.Load()
	}
	for _, gid := range d.cfg.Guilds {
		guildID, ok := disgoutil.ParseID(gid)
		if !ok {
			log.Warnf("slash: guild id %q is not a valid snowflake; skipping its slash command clear", gid)
			continue
		}
		log.Infof("slash: clearing guild %s slash commands", gid)
		if err := overwrite(api, appID, guildID, nil); err != nil {
			lastErr = fmt.Errorf("clear guild %s slash commands: %w", gid, err)
			log.WithError(err).Warnf("slash: clear guild %s failed; continuing", gid)
			continue
		}
		if useCache {
			delete(cache.Guilds, gid)
		}
	}
	if useCache {
		if err := cache.Save(); err != nil {
			log.WithError(err).Warn("slash: failed to update fingerprint cache after guild clear")
		}
	}
	return lastErr
}

// invalidAppIDError reports an application ID that is not a snowflake. It
// wraps ErrSlashNotConfigured so !pa slash reports it as a configuration
// problem rather than silently doing nothing.
func (d *Dispatcher) invalidAppIDError(action string) error {
	return fmt.Errorf("%w: cannot %s: application id %q is not a valid snowflake", ErrSlashNotConfigured, action, d.appID)
}
