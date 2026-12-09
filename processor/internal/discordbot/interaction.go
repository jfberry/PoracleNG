package discordbot

import (
	"encoding/json"
	"strings"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/delivery"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

// onApplicationCommand routes slash command interactions to the slash
// dispatcher, when configured.
func (b *Bot) onApplicationCommand(e *events.ApplicationCommandInteractionCreate) {
	if b.slash != nil {
		b.slash.HandleCommand(e)
	}
}

// onAutocomplete routes slash option autocomplete to the slash dispatcher,
// when configured.
func (b *Bot) onAutocomplete(e *events.AutocompleteInteractionCreate) {
	if b.slash != nil {
		b.slash.HandleAutocomplete(e)
	}
}

// onComponentInteraction routes message-component interactions: poracle
// alert buttons first, then the autocreate thread-join picker.
func (b *Bot) onComponentInteraction(e *events.ComponentInteractionCreate) {
	c := componentFromEvent(e)
	if c == nil {
		return
	}
	b.handleComponent(c)
}

// componentClick is the part of a message-component interaction the button
// and thread-join handlers read. IDs are Poracle's string IDs.
type componentClick struct {
	customID  string
	messageID string // the message carrying the component; "" when unknown
	channelID string
	userID    string // the clicker: member user in a guild, user in a DM
	member    bool   // a guild interaction (member data present)
	// perms are the clicker's effective permissions in the channel the
	// interaction was raised from (guild interactions only).
	perms discord.Permissions
	// respond answers the interaction; nil in tests that don't check it.
	respond events.InteractionResponderFunc
}

// componentFromEvent converts a disgo component interaction. It returns nil
// when the event or its data is missing.
func componentFromEvent(e *events.ComponentInteractionCreate) *componentClick {
	if e == nil || e.Data == nil {
		return nil
	}
	i := e.ComponentInteraction
	c := &componentClick{
		customID:  e.Data.CustomID(),
		messageID: idOrEmpty(i.Message.ID),
		respond:   e.Respond,
	}
	if ch := i.Channel(); ch.MessageChannel != nil {
		c.channelID = idOrEmpty(ch.ID())
	}
	if m := i.Member(); m != nil {
		c.member = true
		c.perms = m.Permissions
		c.userID = idOrEmpty(m.User.ID)
	} else {
		c.userID = idOrEmpty(interactionUser(i).ID)
	}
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

// handleComponent handles a component click: poracle button clicks claim
// first dibs; if the custom_id isn't ours, the thread-join handler runs.
func (b *Bot) handleComponent(c *componentClick) {
	if b.handleButtonClick(c) {
		return
	}

	masterID, threadID, ok := decodeThreadJoinID(c.customID)
	if !ok {
		return
	}
	if c.userID == "" {
		return
	}

	// Authorisation: the user must currently see the master channel.
	// Discord sends the member's effective permissions for the channel the
	// interaction was raised from, which is the master channel (the picker
	// lives there).
	if !c.member || !c.perms.Has(discord.PermissionViewChannel) {
		respondEphemeral(c, "🙅 You don't have access to this channel.")
		return
	}

	// Already a thread member? No-op per design.
	if b.isThreadMember(threadID, c.userID) {
		respondEphemeral(c, "👌 You're already in this thread.")
		return
	}

	if err := b.addThreadMember(threadID, c.userID); err != nil {
		log.Warnf("discord bot: ThreadMemberAdd master=%s thread=%s user=%s: %v", masterID, threadID, c.userID, err)
		respondEphemeral(c, "❌ Couldn't add you to the thread — please try again later.")
		return
	}
	respondEphemeral(c, "✅ Joined.")
}

// respondEphemeral sends a message visible only to the interaction
// author. When msg is a JSON object containing "embed" / "embeds" /
// "content", those keys are parsed into the matching message fields so a
// DTS-rendered button response shows up as a proper Discord embed rather
// than a JSON blob in the text. Plain text passes through as Content
// unchanged.
func respondEphemeral(c *componentClick, msg string) {
	if c == nil || c.respond == nil {
		return
	}
	data := discord.MessageCreate{Flags: discord.MessageFlagEphemeral}
	populateInteractionResponseData(&data, msg)
	if err := c.respond(discord.InteractionResponseTypeCreateMessage, data); err != nil {
		log.Warnf("discord bot: interaction response: %v", err)
	}
}

// populateInteractionResponseData fills data with the appropriate fields
// from msg. JSON-shaped input (the DTS render output for embed-style
// templates) is run through delivery.NormalizeAndExtractImage — same
// coercion the regular alert send path uses, so hex-string colors get
// turned into ints, singular "embed" becomes "embeds[]", and per-embed
// limits are enforced. Non-JSON input becomes Content directly.
func populateInteractionResponseData(data *discord.MessageCreate, msg string) {
	trimmed := strings.TrimSpace(msg)
	if !strings.HasPrefix(trimmed, "{") {
		data.Content = msg
		return
	}
	normalized, _, err := delivery.NormalizeAndExtractImage(json.RawMessage(trimmed), false)
	if err != nil {
		// Not valid JSON — fall back to treating the whole string as
		// content. Operators who meant to send an embed will see
		// the raw text in the ephemeral and notice the missing braces.
		data.Content = msg
		return
	}
	var parsed struct {
		Content string          `json:"content"`
		Embeds  json.RawMessage `json:"embeds"`
	}
	if err := json.Unmarshal(normalized, &parsed); err != nil {
		data.Content = msg
		return
	}
	var embeds []discord.Embed
	if len(parsed.Embeds) > 0 {
		list, ok := disgoutil.DecodeEmbeds(parsed.Embeds)
		if !ok {
			data.Content = msg
			return
		}
		embeds = list
	}
	data.Content = parsed.Content
	data.Embeds = embeds
	// If nothing parsed out (both Content and Embeds empty), keep the
	// raw text as Content so the operator can still see something.
	if data.Content == "" && len(data.Embeds) == 0 {
		data.Content = msg
	}
}

// isThreadMember reports whether userID is a member of threadID. A failed
// lookup (including an ID that is not a snowflake) counts as not a member.
func (b *Bot) isThreadMember(threadID, userID string) bool {
	ids, err := parseIDs(threadID, userID)
	if err != nil {
		return false
	}
	tm, err := b.rest.GetThreadMember(ids[0], ids[1], false)
	return err == nil && tm != nil
}

// addThreadMember adds userID to threadID.
func (b *Bot) addThreadMember(threadID, userID string) error {
	ids, err := parseIDs(threadID, userID)
	if err != nil {
		return err
	}
	return b.rest.AddThreadMember(ids[0], ids[1])
}
