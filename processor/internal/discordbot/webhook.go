package discordbot

import (
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/db"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
	"github.com/pokemon/poracleng/processor/internal/store"
)

// formatWebhookURL is the execute URL stored for a webhook human. The format is
// fixed: existing rows hold it as their ID.
func formatWebhookURL(id, token string) string {
	return fmt.Sprintf("https://discord.com/api/webhooks/%s/%s", id, token)
}

// webhookToken is a webhook's token; only incoming webhooks have one, so
// other kinds give "" (discordgo also left Token empty for them).
func webhookToken(w discord.Webhook) string {
	switch h := w.(type) {
	case discord.IncomingWebhook:
		return h.Token
	case *discord.IncomingWebhook:
		return h.Token
	}
	return ""
}

// channelWebhooks lists a channel's webhooks.
func (b *Bot) channelWebhooks(channelID string) ([]discord.Webhook, error) {
	ids, err := parseIDs(channelID)
	if err != nil {
		return nil, err
	}
	return b.rest.GetWebhooks(ids[0])
}

// createWebhook creates a webhook with no avatar in channelID.
func (b *Bot) createWebhook(channelID, name string) (*discord.IncomingWebhook, error) {
	ids, err := parseIDs(channelID)
	if err != nil {
		return nil, err
	}
	wh, err := b.rest.CreateWebhook(ids[0], discord.WebhookCreate{Name: name})
	if err != nil {
		return nil, err
	}
	if wh == nil {
		return nil, fmt.Errorf("discord: create webhook in %s: empty response", channelID)
	}
	return wh, nil
}

// fetchChannel reads a channel over REST.
func (b *Bot) fetchChannel(id string) (*discordroles.Channel, error) {
	return b.newRolesClient().Channel(id)
}

// dmText sends text to userID's DM channel, ignoring failures (the callers
// did so with discordgo too).
func (b *Bot) dmText(userID, text string) {
	if ch, err := b.dmChannelID(userID); err == nil {
		_, _ = b.sendText(ch, text)
	}
}

func (b *Bot) handleWebhook(m *discordgo.MessageCreate, args []string) {
	if !bot.IsAdmin(b.Cfg, "discord", m.Author.ID) {
		_ = b.react(m.ChannelID, m.ID, "🙅")
		return
	}

	isDM := m.GuildID == ""

	// Must be in a guild channel, not DM
	if isDM {
		_, _ = b.sendText(m.ChannelID, "This needs to be run from within a channel on the appropriate guild")
		return
	}

	// Parse name<value> from args
	var webhookName string
	for _, arg := range args {
		if match := nameRe.FindStringSubmatch(arg); match != nil {
			webhookName = match[1]
		}
	}

	// Determine subcommand
	subcommand := ""
	if len(args) > 0 {
		subcommand = args[0]
	}

	prefix := b.Cfg.Discord.Prefix
	if prefix == "" {
		prefix = "!"
	}

	switch subcommand {
	case "list":
		b.handleWebhookList(m)
	case "create":
		b.handleWebhookCreate(m, webhookName)
	case "add":
		b.handleWebhookAdd(m, webhookName)
	case "remove":
		b.handleWebhookRemove(m, webhookName)
	default:
		_, _ = b.sendText(m.ChannelID, fmt.Sprintf(
			"Usage: `%swebhook list` | `%swebhook add [name:webhookname]` | `%swebhook remove [name:webhookname]` | `%swebhook create`",
			prefix, prefix, prefix, prefix))
	}
}

func (b *Bot) handleWebhookList(m *discordgo.MessageCreate) {
	ch, _ := b.fetchChannel(m.ChannelID)
	channelName := m.ChannelID
	channelType := "text"
	if ch != nil {
		channelName = ch.Name
		switch ch.Type {
		case discordroles.ChannelText:
			channelType = "GUILD_TEXT"
		case discordroles.ChannelNews:
			channelType = "GUILD_NEWS"
		default:
			channelType = fmt.Sprintf("type:%d", ch.Type)
		}
	}

	hooks, err := b.channelWebhooks(m.ChannelID)
	if err != nil {
		log.Warnf("discord bot: fetch webhooks for channel %s: %v", m.ChannelID, err)
		_, _ = b.sendText(m.ChannelID, "I have not been allowed to manage webhooks! Check bot permissions.")
		return
	}

	// Send results to DM (matching alerter behavior)
	dmCh, err := b.dmChannelID(m.Author.ID)
	if err != nil {
		log.Warnf("discord bot: create DM for webhook list: %v", err)
		_, _ = b.sendText(m.ChannelID, "Could not send DM — check your privacy settings")
		return
	}

	_, _ = b.sendText(dmCh, fmt.Sprintf("This is %s Channel: %s", channelType, channelName))

	if len(hooks) == 0 {
		_, _ = b.sendText(dmCh, "No webhooks found in this channel")
		return
	}

	for _, hook := range hooks {
		url := formatWebhookURL(disgoutil.IDString(hook.ID()), webhookToken(hook))
		_, _ = b.sendText(dmCh, fmt.Sprintf("%s | %s", hook.Name(), url))
	}

	_, _ = b.sendText(m.ChannelID, "Webhook list sent to your DMs")
}

func (b *Bot) handleWebhookCreate(m *discordgo.MessageCreate, name string) {
	if name == "" {
		name = bot.PoracleWebhookName
	}

	// Check if there's already a Poracle webhook
	hooks, err := b.channelWebhooks(m.ChannelID)
	if err != nil {
		log.Warnf("discord bot: fetch webhooks: %v", err)
		_, _ = b.sendText(m.ChannelID, "Failed to fetch webhooks")
		return
	}

	dmCh, err := b.dmChannelID(m.Author.ID)
	if err != nil {
		log.Warnf("discord bot: create DM for webhook create: %v", err)
		return
	}

	for _, hook := range hooks {
		if hook.Name() == name {
			url := formatWebhookURL(disgoutil.IDString(hook.ID()), webhookToken(hook))
			_, _ = b.sendText(dmCh, fmt.Sprintf("There is an existing %s webhook %s", name, url))
			return
		}
	}

	wh, err := b.createWebhook(m.ChannelID, name)
	if err != nil {
		log.Warnf("discord bot: create webhook in %s: %v", m.ChannelID, err)
		_, _ = b.sendText(m.ChannelID, "Failed to create webhook")
		return
	}

	url := formatWebhookURL(disgoutil.IDString(wh.ID()), wh.Token)
	_, _ = b.sendText(dmCh, fmt.Sprintf("I created a new webhook %s %s", wh.Name(), url))
}

func (b *Bot) handleWebhookAdd(m *discordgo.MessageCreate, name string) {
	// Check if channel is already registered as bot-controlled
	existing, _ := b.Humans.Get(m.ChannelID)
	if existing != nil {
		b.dmText(m.Author.ID, "This channel is already registered under bot control - `channel remove` first")
		_ = b.react(m.ChannelID, m.ID, "👌")
		return
	}

	// Determine webhook name
	if name == "" {
		ch, err := b.fetchChannel(m.ChannelID)
		if err != nil {
			log.Warnf("discord bot: get channel for webhook add: %v", err)
			name = m.ChannelID
		} else {
			name = ch.Name
		}
	}

	// Webhook names cannot contain underscores
	if strings.Contains(name, "_") {
		b.dmText(m.Author.ID, "A poracle webhook name cannot contain an underscore (_) - use name parameter to override")
		_ = b.react(m.ChannelID, m.ID, "👌")
		return
	}

	// Check if name is already in use
	var count int
	b.DB.Get(&count, "SELECT COUNT(*) FROM humans WHERE name = ?", name)
	if count > 0 {
		b.dmText(m.Author.ID, fmt.Sprintf("A webhook or channel with the name %s already exists", name))
		_ = b.react(m.ChannelID, m.ID, "👌")
		return
	}

	// Create or find a Discord webhook in the channel
	var webhookURL string
	hooks, err := b.channelWebhooks(m.ChannelID)
	if err != nil {
		log.Warnf("discord bot: fetch webhooks for add: %v", err)
		_, _ = b.sendText(m.ChannelID, "Failed to fetch webhooks")
		return
	}

	dmCh, _ := b.dmChannelID(m.Author.ID)

	for _, hook := range hooks {
		if hook.Name() == bot.PoracleWebhookName {
			webhookURL = formatWebhookURL(disgoutil.IDString(hook.ID()), webhookToken(hook))
			if dmCh != "" {
				_, _ = b.sendText(dmCh, fmt.Sprintf("There is an existing Poracle webhook %s", webhookURL))
			}
			break
		}
	}

	if webhookURL == "" {
		wh, err := b.createWebhook(m.ChannelID, bot.PoracleWebhookName)
		if err != nil {
			log.Warnf("discord bot: create webhook in %s: %v", m.ChannelID, err)
			_, _ = b.sendText(m.ChannelID, "Failed to create webhook")
			return
		}
		webhookURL = formatWebhookURL(disgoutil.IDString(wh.ID()), wh.Token)
		if dmCh != "" {
			_, _ = b.sendText(dmCh, fmt.Sprintf("I created a new webhook %s %s", wh.Name(), webhookURL))
		}
	}

	// Register the webhook
	h := &store.Human{
		ID:      webhookURL,
		Type:    bot.TypeWebhook,
		Name:    name,
		Enabled: true,
	}
	if err := b.Humans.Create(h); err != nil {
		log.Errorf("discord bot: create human for webhook %s: %v", name, err)
		_, _ = b.sendText(m.ChannelID, "Failed to register webhook, check logs")
		return
	}

	// Create default profile
	if err := b.Humans.CreateDefaultProfile(webhookURL, name, nil, 0, 0); err != nil {
		log.Warnf("discord bot: create default profile for webhook %s: %v", name, err)
	}

	_ = b.react(m.ChannelID, m.ID, "✅")

	if b.ReloadFunc != nil {
		b.ReloadFunc()
	}
}

func (b *Bot) handleWebhookRemove(m *discordgo.MessageCreate, name string) {
	// Check if channel is registered as bot-controlled
	existing, _ := b.Humans.Get(m.ChannelID)
	if existing != nil {
		b.dmText(m.Author.ID, "This channel is already registered under bot control - `channel remove` first")
		_ = b.react(m.ChannelID, m.ID, "👌")
		return
	}

	if name == "" {
		ch, err := b.fetchChannel(m.ChannelID)
		if err != nil {
			log.Warnf("discord bot: get channel for webhook remove: %v", err)
			name = m.ChannelID
		} else {
			name = ch.Name
		}
	}

	var webhookID string
	err := b.DB.Get(&webhookID, `SELECT id FROM humans WHERE name = ? AND type = 'webhook' LIMIT 1`, name)
	if err != nil || webhookID == "" {
		b.dmText(m.Author.ID, fmt.Sprintf("A webhook or channel with the name %s cannot be found", name))
		_ = b.react(m.ChannelID, m.ID, "👌")
		return
	}

	if err := db.DeleteHumanAndTracking(b.DB, webhookID); err != nil {
		log.Errorf("discord bot: delete webhook %s: %v", name, err)
		_, _ = b.sendText(m.ChannelID, "Failed to remove webhook, check logs")
		return
	}

	_ = b.react(m.ChannelID, m.ID, "✅")

	if b.ReloadFunc != nil {
		b.ReloadFunc()
	}
}
