package discordbot

import (
	"github.com/disgoorg/disgo/cache"

	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

// Every read of the gateway cache goes through these accessors so the cache
// backend can change without touching the rest of the bot. They are safe
// before READY and with no client: identity is "" and lookups miss. An ID
// that is not a snowflake is a miss.

// caches returns the disgo gateway cache, or nil when there is no client.
func (b *Bot) caches() cache.Caches {
	if b == nil || b.client == nil {
		return nil
	}
	return b.client.Caches
}

// botUserID is the bot's own user ID, "" until the gateway READY lands.
func (b *Bot) botUserID() string {
	c := b.caches()
	if c == nil {
		return ""
	}
	self, ok := c.SelfUser()
	if !ok || self.ID == 0 {
		return ""
	}
	return disgoutil.IDString(self.ID)
}

// botUserName is the bot's own username, "" until READY.
func (b *Bot) botUserName() string {
	c := b.caches()
	if c == nil {
		return ""
	}
	self, ok := c.SelfUser()
	if !ok {
		return ""
	}
	return self.Username
}

// cachedGuildIDs lists the guilds the gateway has told us about: the cached
// guilds plus those READY listed that have not arrived yet (still unready).
func (b *Bot) cachedGuildIDs() []string {
	c := b.caches()
	if c == nil {
		return nil
	}
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	// Unready first: disgo adds a guild to the cache before it clears the
	// guild's unready flag, so a guild mid-transition is in at least one of
	// the two reads in this order (and in neither in the other).
	for _, id := range c.UnreadyGuildIDs() {
		add(disgoutil.IDString(id))
	}
	for g := range c.Guilds() {
		add(disgoutil.IDString(g.ID))
	}
	return ids
}

// cachedGuildName returns a cached guild's name, or false on a miss.
func (b *Bot) cachedGuildName(id string) (string, bool) {
	c := b.caches()
	gID, ok := disgoutil.ParseID(id)
	if c == nil || !ok {
		return "", false
	}
	g, ok := c.Guild(gID)
	if !ok || g.Name == "" {
		return "", false
	}
	return g.Name, true
}

// cachedMember returns the role IDs of a cached guild member.
func (b *Bot) cachedMember(guildID, userID string) ([]string, bool) {
	c := b.caches()
	if c == nil {
		return nil, false
	}
	ids, err := parseIDs(guildID, userID)
	if err != nil {
		return nil, false
	}
	m, ok := c.Member(ids[0], ids[1])
	if !ok {
		return nil, false
	}
	roles := make([]string, 0, len(m.RoleIDs))
	for _, r := range m.RoleIDs {
		roles = append(roles, disgoutil.IDString(r))
	}
	return roles, true
}

// cachedChannel returns a cached guild channel or thread, or false on a miss.
func (b *Bot) cachedChannel(id string) (discordroles.Channel, bool) {
	c := b.caches()
	chID, ok := disgoutil.ParseID(id)
	if c == nil || !ok {
		return discordroles.Channel{}, false
	}
	ch, ok := c.Channel(chID)
	if !ok {
		return discordroles.Channel{}, false
	}
	return *toChannel(ch), true
}
