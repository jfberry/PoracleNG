package discordbot

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/community"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
	"github.com/pokemon/poracleng/processor/internal/dts"
	"github.com/pokemon/poracleng/processor/internal/geofence"
	"github.com/pokemon/poracleng/processor/internal/humanlock"
	"github.com/pokemon/poracleng/processor/internal/i18n"
	"github.com/pokemon/poracleng/processor/internal/state"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// DiscordUserInfo holds the display name and roles for a Discord user across all guilds.
type DiscordUserInfo struct {
	Name  string
	Roles []string
}

// Reconciliation implements Discord user/channel reconciliation.
// It syncs Discord role membership with Poracle user registration.
//
// Every Discord ID is parsed before any request. An ID that is not a
// snowflake is never read as "not found": it makes no request and takes no
// destructive path (disable, delete, role removal, DM). The lookup is
// skipped with a warning instead.
type Reconciliation struct {
	rest         rest.Rest
	humanStore   store.HumanStore
	cfg          *config.Config
	translations *i18n.Bundle
	dtsStore     *dts.TemplateStore
	// stateMgr gives reconciliation the live fence list, without which it
	// cannot apply userSelectable or exemptFromAreaSecurity when pruning (#243).
	stateMgr *state.Manager
	log      *log.Entry

	// stopping is set by Stop when the bot shuts down. A reconcile started
	// after that would run against a REST client that is closing (every
	// request fails), so it is skipped.
	stopping atomic.Bool

	// Greeting rate limiting: max 10 per minute to avoid Discord ban.
	greetingCount      int
	lastGreetingMinute int64
	mu                 sync.Mutex
}

// NewReconciliation creates a new Reconciliation instance.
func NewReconciliation(
	restClient rest.Rest,
	humanStore store.HumanStore,
	cfg *config.Config,
	translations *i18n.Bundle,
	dtsStore *dts.TemplateStore,
	stateMgr *state.Manager,
) *Reconciliation {
	return &Reconciliation{
		rest:         restClient,
		humanStore:   humanStore,
		cfg:          cfg,
		translations: translations,
		dtsStore:     dtsStore,
		stateMgr:     stateMgr,
		log:          log.WithField("component", "reconciliation-discord"),
	}
}

// Stop marks the reconciler as shutting down: single-user reconciles and the
// periodic sync started from now on do nothing.
func (r *Reconciliation) Stop() {
	if r != nil {
		r.stopping.Store(true)
	}
}

// stopped reports whether Stop has been called.
func (r *Reconciliation) stopped() bool {
	return r == nil || r.stopping.Load()
}

// fences returns the live fence list, or nil when no state is loaded. nil
// means "unknown", and the prune paths treat it as a reason to skip.
func (r *Reconciliation) fences() []geofence.Fence {
	if r.stateMgr == nil {
		return nil
	}
	st := r.stateMgr.Get()
	if st == nil {
		return nil
	}
	return st.Fences
}

// LoadAllGuildUsers fetches all non-bot members across all configured guilds.
// Returns a map of userID -> DiscordUserInfo with merged roles from all guilds.
// Implements a 15-second stagger between guild fetches to avoid gateway rate limits.
func (r *Reconciliation) LoadAllGuildUsers() (map[string]*DiscordUserInfo, error) {
	userList := make(map[string]*DiscordUserInfo)

	r.log.Info("Loading all guild users...")

	for gi, guildID := range r.cfg.Discord.Guilds {
		if guildID == "" {
			continue
		}
		r.log.Infof("Loading guild id %s ...", guildID)

		// Stagger guild member fetches to avoid gateway opcode 8 rate limits.
		if gi > 0 {
			time.Sleep(15 * time.Second)
		}

		// An unparseable guild aborts the sync like a failed listing: read as
		// an empty guild, every member of it would look as if they had left.
		gID, ok := disgoutil.ParseID(guildID)
		if !ok {
			r.log.Errorf("Problem accessing guild %s: not a valid guild ID", guildID)
			return nil, fmt.Errorf("fetch guild %s members: %w", guildID, errUnknownID)
		}

		allMembers, err := r.guildMembers(gID)
		if err != nil {
			r.log.Errorf("Problem accessing guild %s: %v", guildID, err)
			return nil, fmt.Errorf("fetch guild %s members: %w", guildID, err)
		}

		memberCount := 0
		for _, member := range allMembers {
			if member.User.ID == 0 || member.User.Bot {
				continue
			}
			memberCount++

			roleList := discordroles.MemberRoleIDs(guildID, roleIDStrings(member.RoleIDs))
			userID := disgoutil.IDString(member.User.ID)

			existing, ok := userList[userID]
			if !ok {
				userList[userID] = &DiscordUserInfo{
					Name:  stripEmojis(memberName(member)),
					Roles: roleList,
				}
			} else {
				existing.Roles = append(existing.Roles, roleList...)
			}
		}
		r.log.Infof("Loading guild id %s complete with %d members...", guildID, memberCount)
	}

	r.log.Info("Loading all guild users complete...")
	return userList, nil
}

// memberPageSize is the largest page Discord serves for List Guild Members.
const memberPageSize = 1000

// guildMembers pages through every member of a guild, 1000 at a time, each
// page after the last user ID of the one before, until a short page.
func (r *Reconciliation) guildMembers(guildID snowflake.ID) ([]discord.Member, error) {
	var all []discord.Member
	var after snowflake.ID
	for {
		members, err := r.rest.GetMembers(guildID, memberPageSize, after)
		if err != nil {
			return nil, err
		}
		all = append(all, members...)
		if len(members) < memberPageSize {
			return all, nil
		}
		after = members[len(members)-1].User.ID
	}
}

// memberName is the member's nick, else global name, else username.
func memberName(m discord.Member) string {
	if m.Nick != nil && *m.Nick != "" {
		return *m.Nick
	}
	if m.User.GlobalName != nil && *m.User.GlobalName != "" {
		return *m.User.GlobalName
	}
	return m.User.Username
}

func roleIDStrings(ids []snowflake.ID) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, disgoutil.IDString(id))
	}
	return out
}

// SyncDiscordRole performs a full periodic reconciliation of Discord users.
// It loads all humans, loads all guild members, and reconciles each.
func (r *Reconciliation) SyncDiscordRole(registerNewUsers, syncNames, removeInvalidUsers bool) {
	if r.stopped() {
		r.log.Info("User role check skipped: shutting down")
		return
	}
	r.log.Info("User role membership to Poracle users starting...")

	usersToCheck, err := r.humanStore.ListByType("discord:user")
	if err != nil {
		r.log.Errorf("User role check failed: load humans: %v", err)
		return
	}

	// Filter out admins.
	filtered := usersToCheck[:0]
	for _, u := range usersToCheck {
		if !isAdminID(r.cfg, u.ID) {
			filtered = append(filtered, u)
		}
	}
	usersToCheck = filtered

	discordUserList, err := r.LoadAllGuildUsers()
	if err != nil {
		r.log.Errorf("User role check failed: load guild users: %v", err)
		return
	}

	checked := make(map[string]bool, len(usersToCheck))

	for _, user := range usersToCheck {
		if r.stopped() {
			r.log.Info("User role check stopped: shutting down")
			return
		}
		checked[user.ID] = true
		r.ReconcileUser(user.ID, user, discordUserList[user.ID], syncNames, removeInvalidUsers)
	}

	if registerNewUsers {
		r.log.Info("Find qualified users missing from Poracle users starting...")
		for id, discordUser := range discordUserList {
			if r.stopped() {
				r.log.Info("User role check stopped: shutting down")
				return
			}
			if !isAdminID(r.cfg, id) && !checked[id] {
				r.ReconcileUser(id, nil, discordUser, syncNames, removeInvalidUsers)
			}
		}
		r.log.Info("Find qualified users missing from Poracle users complete...")
	}

	r.log.Info("User role membership to Poracle users complete...")
}

// ReconcileSingleUser fetches a single user's roles from all guilds and reconciles.
// Called from event handlers (guildMemberUpdate, guildMemberRemove).
func (r *Reconciliation) ReconcileSingleUser(id string, removeInvalidUsers bool) {
	// Never reconcile admins — they should not be disabled by role changes
	if isAdminID(r.cfg, id) {
		return
	}
	if r.stopped() {
		r.log.Debugf("Check (single) user %s skipped: shutting down", id)
		return
	}

	r.log.Debugf("Check (single) user %s", id)

	// Parse every ID before any request. An unparseable user or guild ID is
	// not "not in the guild" (a 404): with no roles the user would be
	// disabled or deleted, so the whole check is skipped instead.
	userID, ok := disgoutil.ParseID(id)
	if !ok {
		r.log.Warnf("Check (single) user %s skipped: not a valid user ID", id)
		return
	}
	guildIDs := make(map[string]snowflake.ID, len(r.cfg.Discord.Guilds))
	for _, guildID := range r.cfg.Discord.Guilds {
		if guildID == "" {
			continue
		}
		gID, ok := disgoutil.ParseID(guildID)
		if !ok {
			r.log.Warnf("Check (single) user %s skipped: guild %s is not a valid guild ID", id, guildID)
			return
		}
		guildIDs[guildID] = gID
	}

	roleList := make([]string, 0)
	name := ""

	for _, guildID := range r.cfg.Discord.Guilds {
		if guildID == "" {
			continue
		}

		member, err := r.rest.GetMember(guildIDs[guildID], userID)
		if err != nil {
			// A 404 means the user is not in this guild — skip.
			if disgoutil.RESTStatus(err) == 404 {
				continue
			}
			// Any other error leaves this guild's roles unknown. Reconciling
			// on the roles from the other guilds could disable or delete
			// the user (or prune their areas), so nothing changes.
			r.log.Warnf("Check (single) user %s skipped: cannot load guild %s member: %v", id, guildID, err)
			return
		}

		if member != nil {
			if name == "" {
				name = stripEmojis(memberName(*member))
			}
			roleList = append(roleList, discordroles.MemberRoleIDs(guildID, roleIDStrings(member.RoleIDs))...)
		}
	}

	user, err := r.humanStore.Get(id)
	if err != nil {
		r.log.Errorf("Check single user %s: select human: %v", id, err)
		return
	}

	r.ReconcileUser(id, user, &DiscordUserInfo{
		Name:  name,
		Roles: roleList,
	}, false, removeInvalidUsers)
}

// ReconcileUser is the core reconciliation logic for a single user.
// It compares the user's current state in the DB with their Discord roles
// and creates, reactivates, disables, or updates the user as needed.
func (r *Reconciliation) ReconcileUser(id string, user *store.Human, discordUser *DiscordUserInfo, syncNames, removeInvalidUsers bool) {
	defer func() {
		if rv := recover(); rv != nil {
			r.log.Errorf("Synchronisation of Poracle user %s panicked: %v", id, rv)
		}
	}()

	// An ID that is not a snowflake names no Discord user: never create,
	// disable or delete on its account (the periodic sync would otherwise
	// find it in no guild and treat it as having lost its role).
	if _, ok := disgoutil.ParseID(id); !ok {
		r.log.Warnf("Check user %s skipped: not a valid user ID", id)
		return
	}

	// Hold the per-human write lock for the whole reconcile (create,
	// reactivate, disable, delete). Nothing called from here locks again.
	defer humanlock.Lock(id)()

	r.log.Debugf("Check user %s", id)

	var roleList []string
	name := ""
	if discordUser != nil {
		roleList = discordUser.Roles
		name = discordUser.Name
	}

	// Compute blocked_alerts from command_security.
	blocked := bot.BlockedAlerts(r.cfg, id, roleList)

	if !r.cfg.Area.Enabled {
		r.reconcileNonAreaSecurity(id, user, name, roleList, blocked, syncNames, removeInvalidUsers)
	} else {
		r.reconcileAreaSecurity(id, user, name, roleList, blocked, syncNames, removeInvalidUsers)
	}
}

// reconcileNonAreaSecurity handles reconciliation when area security is disabled.
// Simple user_role membership check.
func (r *Reconciliation) reconcileNonAreaSecurity(id string, user *store.Human, name string, roleList []string, blocked *string, syncNames, removeInvalidUsers bool) {
	if len(r.cfg.Discord.UserRole) == 0 {
		return
	}

	before := user != nil && !user.AdminDisable
	after := hasAnyRole(roleList, r.cfg.Discord.UserRole)

	if !before && after {
		if user == nil {
			// Create new user.
			r.log.Infof("Create user %s %s", id, name)

			h := &store.Human{
				ID:            id,
				Type:          bot.TypeDiscordUser,
				Name:          name,
				Enabled:       true,
				BlockedAlerts: parseBlockedAlertsJSON(blocked),
			}

			if err := r.humanStore.Create(h); err != nil {
				r.log.Errorf("Create user %s: %v", id, err)
				return
			}
			if err := r.humanStore.CreateDefaultProfile(id, name, nil, 0, 0); err != nil {
				r.log.Errorf("Create default profile for %s: %v", id, err)
			}
			r.SendGreetings(id)

		} else if user.AdminDisable && user.DisabledDate.Valid {
			// Reactivate user.
			r.log.Infof("Reactivate user %s %s", id, name)

			updates := map[string]any{
				"admin_disable":  0,
				"disabled_date":  nil,
				"blocked_alerts": nullableSqlArg(blocked),
			}
			if err := r.humanStore.Update(id, updates); err != nil {
				r.log.Errorf("Reactivate user %s: %v", id, err)
				return
			}
			r.SendGreetings(id)
		}
	}

	if before && !after {
		if user != nil && removeInvalidUsers {
			r.DisableUser(user)
		}
	}

	if before && after {
		updates := make(map[string]any)
		if syncNames && user.Name != name && name != "" {
			updates["name"] = name
		}

		if !sameBlockedAlerts(user.BlockedAlerts, blocked) {
			updates["blocked_alerts"] = nullableSqlArg(blocked)
		}

		if len(updates) > 0 {
			if err := r.humanStore.Update(id, updates); err != nil {
				r.log.Errorf("Update user %s: %v", id, err)
				return
			}
			r.log.Infof("Update user %s %s", id, name)
		}
	}
}

// reconcileAreaSecurity handles reconciliation when area security is enabled.
// Builds community membership from roles matching community discord.user_role.
func (r *Reconciliation) reconcileAreaSecurity(id string, user *store.Human, name string, roleList []string, blocked *string, syncNames, removeInvalidUsers bool) {
	// Build community list from roles.
	var communityList []string
	for _, comm := range r.cfg.Area.Communities {
		if hasAnyRole(roleList, comm.Discord.UserRole) {
			communityList = append(communityList, strings.ToLower(comm.Name))
		}
	}

	before := user != nil && !user.AdminDisable
	after := len(communityList) > 0
	areaRestriction := community.CalculateLocationRestrictions(r.cfg.Area.Communities, communityList)

	if !before && after {
		if user == nil {
			// Create new user with community membership.
			r.log.Infof("Create user %s %s with communities %v", id, name, communityList)

			h := &store.Human{
				ID:                  id,
				Type:                bot.TypeDiscordUser,
				Name:                name,
				Enabled:             true,
				CommunityMembership: communityList,
				AreaRestriction:     areaRestriction,
				BlockedAlerts:       parseBlockedAlertsJSON(blocked),
			}

			if err := r.humanStore.Create(h); err != nil {
				r.log.Errorf("Create user %s: %v", id, err)
				return
			}
			if err := r.humanStore.CreateDefaultProfile(id, name, nil, 0, 0); err != nil {
				r.log.Errorf("Create default profile for %s: %v", id, err)
			}
			r.SendGreetings(id)

		} else if user.AdminDisable && user.DisabledDate.Valid {
			// Reactivate user with community membership.
			r.log.Infof("Reactivate user %s %s with communities %v", id, name, communityList)

			areaRestrictionJSON, _ := json.Marshal(areaRestriction)
			communityJSON, _ := json.Marshal(communityList)
			updates := map[string]any{
				"admin_disable":        0,
				"disabled_date":        nil,
				"area_restriction":     string(areaRestrictionJSON),
				"community_membership": string(communityJSON),
				"blocked_alerts":       nullableSqlArg(blocked),
			}
			if err := r.humanStore.Update(id, updates); err != nil {
				r.log.Errorf("Reactivate user %s: %v", id, err)
				return
			}
			r.SendGreetings(id)
		}
	}

	if before && !after {
		if user != nil && removeInvalidUsers {
			r.DisableUser(user)
		}
	}

	if before && after {
		updates := make(map[string]any)
		if syncNames && user.Name != name && name != "" {
			updates["name"] = name
		}

		if !sameBlockedAlerts(user.BlockedAlerts, blocked) {
			updates["blocked_alerts"] = nullableSqlArg(blocked)
		}

		// Check area_restriction changes.
		if !bot.HaveSameContents(areaRestriction, user.AreaRestriction) {
			areaRestrictionJSON, _ := json.Marshal(areaRestriction)
			updates["area_restriction"] = string(areaRestrictionJSON)
		}

		communityChanged := !bot.HaveSameContents(communityList, user.CommunityMembership)

		// Check community_membership changes.
		if communityChanged {
			communityJSON, _ := json.Marshal(communityList)
			updates["community_membership"] = string(communityJSON)
		}

		// A membership change may leave areas this human can no longer hold.
		// Pruned through PermittedAreas so exempt and trusted-granted fences
		// survive. Runs BEFORE the membership save so a failed prune is retried
		// next cycle. override_areas always; humans.area only when the operator
		// has asserted their community config is complete (#243).
		if communityChanged {
			fences := r.fences()
			if len(fences) == 0 {
				r.log.Warnf("prune areas for %s skipped: no geofences loaded", id)
			} else {
				after := &store.Human{ID: id, CommunityMembership: communityList, AreaRestriction: areaRestriction}
				removed, err := bot.PruneForMembership(r.humanStore, fences, r.cfg, after,
					slices.Contains(r.cfg.Discord.Admins, id),
					bot.PruneOptions{Overrides: true, UserAreas: r.cfg.Reconciliation.Discord.PruneUserAreas})
				if err != nil {
					// Keep the membership change pending so the next cycle
					// retries the prune (the prune is idempotent).
					r.log.Errorf("prune areas for %s: %v", id, err)
					delete(updates, "community_membership")
					delete(updates, "area_restriction")
				}
				if len(removed) > 0 {
					r.log.Infof("Pruned areas %v from %s after community change", removed, id)
				}
			}
		}

		if len(updates) > 0 {
			if err := r.humanStore.Update(id, updates); err != nil {
				r.log.Errorf("Update user %s: %v", id, err)
				return
			}
			r.log.Infof("Update user %s %s with communities %v", id, name, communityList)
		}
	}
}

// DisableUser disables or deletes a user based on roleCheckMode.
func (r *Reconciliation) DisableUser(user *store.Human) {
	switch r.cfg.General.RoleCheckMode {
	case "disable-user":
		if !user.AdminDisable {
			if err := r.humanStore.SetAdminDisable(user.ID, true); err != nil {
				r.log.Errorf("Disable user %s: %v", user.ID, err)
				return
			}
			r.log.Infof("Disable user %s %s", user.ID, user.Name)
			r.RemoveRoles(user)
			r.SendGoodbye(user.ID)
		}

	case "delete":
		if err := r.humanStore.Delete(user.ID); err != nil {
			r.log.Errorf("Delete user %s: %v", user.ID, err)
			return
		}
		r.log.Infof("Delete user %s %s", user.ID, user.Name)
		r.RemoveRoles(user)
		r.SendGoodbye(user.ID)

	default:
		r.log.Infof("Not removing invalid user %s [roleCheckMode is ignored]", user.ID)
	}
}

// SendGreetings sends a DTS greeting message via DM.
// Rate limited to max 10 per minute to avoid Discord ban.
func (r *Reconciliation) SendGreetings(id string) {
	if r.cfg.Discord.DisableAutoGreetings {
		return
	}

	r.mu.Lock()
	currentMinute := time.Now().Unix() / 60
	if r.lastGreetingMinute == currentMinute {
		r.greetingCount++
		if r.greetingCount > 10 {
			r.mu.Unlock()
			r.log.Warnf("Did not send greeting to %s - attempting to avoid ban (%d messages in this minute)", id, r.greetingCount)
			return
		}
	} else {
		r.greetingCount = 0
		r.lastGreetingMinute = currentMinute
	}
	r.mu.Unlock()

	// Render greeting template.
	platform := "discord"
	prefix := r.cfg.Discord.Prefix
	if prefix == "" {
		prefix = "!"
	}

	view := map[string]any{
		"prefix": prefix,
	}

	// Select in [general] locale — the same language the greeting renders in.
	tmpl := r.dtsStore.Greeting(platform, r.cfg.General.Locale)
	if tmpl == nil {
		r.log.Debug("No greeting template found")
		return
	}

	result, err := dts.ExecTemplate(tmpl, view, r.cfg.General.Locale, platform)
	if err != nil {
		r.log.Errorf("Cannot render greeting for %s: %v", id, err)
		return
	}

	// Create DM channel and send.
	chID, err := r.dmChannel(id)
	if err != nil {
		r.log.Errorf("Cannot create DM channel for %s: %v", id, err)
		return
	}

	// Parse the rendered JSON into a Discord message.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(result), &raw); err != nil {
		// Not JSON, send as plain text.
		if _, err := r.rest.CreateMessage(chID, discord.MessageCreate{Content: result}); err != nil {
			r.log.Errorf("Cannot send welcome message to %s: %v", id, err)
		}
		return
	}

	var content string
	if c, ok := raw["content"]; ok {
		_ = json.Unmarshal(c, &content)
	}

	// embed → embeds normalization: a plural "embeds" replaces a singular
	// "embed". Each embed decodes with the lenient JSON shape.
	var embeds []discord.Embed
	if e, ok := raw["embed"]; ok {
		if embed, ok := disgoutil.DecodeEmbed(e); ok {
			embeds = []discord.Embed{embed}
		}
	}
	if e, ok := raw["embeds"]; ok {
		if list, ok := disgoutil.DecodeEmbeds(e); ok {
			embeds = list
		}
	}

	msg := discord.MessageCreate{Content: content, Embeds: embeds}
	if msg.Content != "" || len(msg.Embeds) > 0 {
		if _, err := r.rest.CreateMessage(chID, msg); err != nil {
			r.log.Errorf("Cannot send welcome message to %s: %v", id, err)
		}
	}
}

// dmChannel opens (or reuses) the DM channel with userID. An ID that is not
// a snowflake fails with errUnknownID and no request.
func (r *Reconciliation) dmChannel(userID string) (snowflake.ID, error) {
	ids, err := parseIDs(userID)
	if err != nil {
		return 0, err
	}
	ch, err := r.rest.CreateDMChannel(ids[0])
	if err != nil {
		return 0, err
	}
	if ch == nil {
		return 0, fmt.Errorf("discord: DM channel for %s: empty response", userID)
	}
	return ch.ID(), nil
}

// roles is the discordroles adapter on the reconciler's REST client. It
// parses every ID first (errUnknownID, no request, for a bad one).
func (r *Reconciliation) roles() *rolesClient {
	return &rolesClient{rest: r.rest}
}

// SendGoodbye sends the configured lost role message via DM.
func (r *Reconciliation) SendGoodbye(id string) {
	if r.cfg.Discord.LostRoleMessage == "" {
		return
	}

	chID, err := r.dmChannel(id)
	if err != nil {
		r.log.Warnf("Could not send goodbye to %s: create DM: %v", id, err)
		return
	}

	if _, err := r.rest.CreateMessage(chID, discord.MessageCreate{Content: r.cfg.Discord.LostRoleMessage}); err != nil {
		r.log.Warnf("Could not send goodbye to %s: %v", id, err)
	}
}

// RemoveRoles removes all subscription roles and exclusive roles from a user
// across all guilds configured in role_subscriptions.
func (r *Reconciliation) RemoveRoles(user *store.Human) {
	subscriptions := r.cfg.Discord.RoleSubscriptionMap()
	if len(subscriptions) == 0 {
		return
	}

	rc := r.roles()
	for guildID, guildDetails := range subscriptions {
		// An unparseable guild or user ID fails with errUnknownID (no
		// request) and is warned about below, like any other lookup error.
		member, err := rc.GuildMember(guildID, user.ID)
		if err != nil {
			// 404 = user not in guild, skip silently.
			if disgoutil.RESTStatus(err) == 404 {
				continue
			}
			r.log.Warnf("RemoveRoles: fetch member %s from guild %s: %v", user.ID, guildID, err)
			continue
		}

		memberRoleSet := make(map[string]bool, len(member.Roles))
		for _, roleID := range member.Roles {
			memberRoleSet[roleID] = true
		}

		// Remove subscription roles.
		for roleName, roleID := range guildDetails.Roles {
			if memberRoleSet[roleID] {
				r.log.Infof("Disable user %s removed role %s", user.ID, roleName)
				if err := rc.GuildMemberRoleRemove(guildID, user.ID, roleID); err != nil {
					r.log.Warnf("RemoveRoles: remove role %s from %s: %v", roleID, user.ID, err)
				}
			}
		}

		// Remove exclusive roles.
		for _, exclusiveGroup := range guildDetails.ExclusiveRoles {
			for roleName, roleID := range exclusiveGroup {
				if memberRoleSet[roleID] {
					r.log.Infof("Disable user %s removed role %s", user.ID, roleName)
					if err := rc.GuildMemberRoleRemove(guildID, user.ID, roleID); err != nil {
						r.log.Warnf("RemoveRoles: remove exclusive role %s from %s: %v", roleID, user.ID, err)
					}
				}
			}
		}
	}
}

// SyncDiscordChannels verifies registered channels still exist, updates names/notes.
func (r *Reconciliation) SyncDiscordChannels(syncNames, syncNotes, removeInvalidChannels bool) {
	r.log.Info("Channel membership to Poracle users starting...")

	channels, err := r.humanStore.ListByTypeEnabled("discord:channel")
	if err != nil {
		r.log.Errorf("Verification of Poracle channels failed: %v", err)
		return
	}

	rc := r.roles()
	for _, user := range channels {
		r.log.Debugf("Check channel %s %s", user.ID, user.Name)

		channel, err := rc.Channel(user.ID)
		if err != nil {
			// Not a snowflake: no request, and never disabled as if deleted.
			if errors.Is(err, errUnknownID) {
				r.log.Warnf("Problem accessing channel %s %s: not a valid channel ID", user.ID, user.Name)
				continue
			}
			// Check for 10003 (Unknown Channel).
			if status := disgoutil.RESTStatus(err); status != 0 {
				if status == 404 {
					if removeInvalidChannels {
						r.log.Infof("Disable channel %s %s", user.ID, user.Name)
						if err := func() error {
							defer humanlock.Lock(user.ID)()
							return r.humanStore.SetAdminDisable(user.ID, true)
						}(); err != nil {
							r.log.Errorf("Disable channel %s: %v", user.ID, err)
						}
					}
					continue
				}
				r.log.Infof("Problem accessing channel %s %s: %v", user.ID, user.Name, err)
				continue
			}
			r.log.Errorf("Verification of Poracle channels failed: channel %s: %v", user.ID, err)
			continue
		}

		name := channel.Name

		// Build notes describing the channel's location in the guild hierarchy.
		// Channels: "GuildName / CategoryName"
		// Threads:  "GuildName / CategoryName / ChannelName"
		isThread := channel.Type == discordroles.ChannelPublicThread ||
			channel.Type == discordroles.ChannelPrivateThread ||
			channel.Type == discordroles.ChannelNewsThread

		notes := ""
		if channel.GuildID != "" {
			guild, err := rc.Guild(channel.GuildID)
			if err == nil && guild != nil {
				notes = guild.Name
			}
			if channel.ParentID != "" {
				parent, err := rc.Channel(channel.ParentID)
				if err == nil && parent != nil {
					if isThread {
						// For threads, ParentID is the channel. Get the category from the channel's ParentID.
						if parent.ParentID != "" {
							category, err := rc.Channel(parent.ParentID)
							if err == nil && category != nil {
								notes += " / " + category.Name
							}
						}
						notes += " / " + parent.Name
					} else {
						// For channels, ParentID is the category.
						notes += " / " + parent.Name
					}
				}
			}
		}

		updates := make(map[string]any)
		if syncNames && user.Name != name && name != "" {
			updates["name"] = name
		}
		if syncNotes && user.Notes != notes && notes != "" {
			updates["notes"] = notes
		}

		// If there is currently an area restriction for a channel, ensure the location restrictions are correct.
		if user.AreaRestriction != nil && len(user.CommunityMembership) > 0 {
			areaRestriction := community.CalculateLocationRestrictions(r.cfg.Area.Communities, user.CommunityMembership)
			if !bot.HaveSameContents(areaRestriction, user.AreaRestriction) {
				areaRestrictionJSON, _ := json.Marshal(areaRestriction)
				updates["area_restriction"] = string(areaRestrictionJSON)
			}
		}

		if len(updates) > 0 {
			err := func() error {
				defer humanlock.Lock(user.ID)()
				return r.humanStore.Update(user.ID, updates)
			}()
			if err != nil {
				r.log.Errorf("Update channel %s: %v", user.ID, err)
				continue
			}
			r.log.Infof("Update channel %s %s", user.ID, name)
		}
	}

	r.log.Info("Channel membership to Poracle users complete...")
}

// --- Helper functions ---

// isAdminID checks if a user ID is in the admin list.
func isAdminID(cfg *config.Config, id string) bool {
	return slices.Contains(cfg.Discord.Admins, id)
}

// hasAnyRole checks if any role in the roleList matches any role in the required list.
func hasAnyRole(roleList, required []string) bool {
	for _, role := range roleList {
		if slices.Contains(required, role) {
			return true
		}
	}
	return false
}

// nullableSqlArg returns the string value or nil for SQL NULL.
func nullableSqlArg(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// parseBlockedAlertsJSON decodes a JSON-array string pointer into a []string.
// Returns nil if the pointer is nil, the input is empty, or parsing fails.
// Used to build *store.Human.BlockedAlerts from bot.BlockedAlerts output
// (which returns a JSON-encoded string for backward compatibility).
func parseBlockedAlertsJSON(blocked *string) []string {
	if blocked == nil || *blocked == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(*blocked), &out); err != nil {
		return nil
	}
	return out
}

// sameBlockedAlerts reports whether the user's current blocked_alerts slice
// matches the JSON-encoded string that bot.BlockedAlerts produced. Both sides
// are compared as sets (order-insensitive).
func sameBlockedAlerts(current []string, desired *string) bool {
	return bot.HaveSameContents(current, parseBlockedAlertsJSON(desired))
}

// stripEmojis removes common emoji characters from a display name.
// Simplified version — strips Unicode emoji ranges.
func stripEmojis(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		// Skip common emoji ranges.
		if r >= 0x1F600 && r <= 0x1F64F { // Emoticons
			continue
		}
		if r >= 0x1F300 && r <= 0x1F5FF { // Misc Symbols
			continue
		}
		if r >= 0x1F680 && r <= 0x1F6FF { // Transport
			continue
		}
		if r >= 0x1F900 && r <= 0x1F9FF { // Supplemental Symbols
			continue
		}
		if r >= 0x2600 && r <= 0x26FF { // Misc Symbols
			continue
		}
		if r >= 0x2700 && r <= 0x27BF { // Dingbats
			continue
		}
		if r >= 0xFE00 && r <= 0xFE0F { // Variation Selectors
			continue
		}
		if r == 0x200D { // Zero Width Joiner
			continue
		}
		b.WriteRune(r)
	}
	result := strings.TrimSpace(b.String())
	if result == "" {
		return s // fallback to original if stripping removed everything
	}
	return result
}
