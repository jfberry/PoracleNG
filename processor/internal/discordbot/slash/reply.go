package slash

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/events"
	"github.com/disgoorg/disgo/rest"
	"github.com/disgoorg/snowflake/v2"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/delivery"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

// responder answers one interaction: the initial response (a deferral or
// autocomplete choices), edits of the deferred response, and follow-ups.
type responder interface {
	deferEphemeral() error
	editOriginal(discord.MessageUpdate) error
	followup(discord.MessageCreate) error
	autocomplete([]discord.AutocompleteChoice) error
}

// interactionsAPI is the REST surface the responder uses after the initial
// response: the interaction-token webhook endpoints.
type interactionsAPI interface {
	UpdateInteractionResponse(applicationID snowflake.ID, interactionToken string, messageUpdate discord.MessageUpdate, opts ...rest.RequestOpt) (*discord.Message, error)
	CreateFollowupMessage(applicationID snowflake.ID, interactionToken string, messageCreate discord.MessageCreate, opts ...rest.RequestOpt) (*discord.Message, error)
}

// eventResponder answers through the gateway event's responder (the
// initial response) and the interaction-token REST endpoints.
type eventResponder struct {
	respond events.InteractionResponderFunc
	api     interactionsAPI
	appID   snowflake.ID
	token   string
}

func (r eventResponder) deferEphemeral() error {
	return r.respond(discord.InteractionResponseTypeDeferredCreateMessage, discord.MessageCreate{Flags: discord.MessageFlagEphemeral})
}

func (r eventResponder) editOriginal(m discord.MessageUpdate) error {
	if r.api == nil {
		return errNoInteractionsAPI
	}
	_, err := r.api.UpdateInteractionResponse(r.appID, r.token, m)
	return err
}

func (r eventResponder) followup(m discord.MessageCreate) error {
	if r.api == nil {
		return errNoInteractionsAPI
	}
	_, err := r.api.CreateFollowupMessage(r.appID, r.token, m)
	return err
}

func (r eventResponder) autocomplete(choices []discord.AutocompleteChoice) error {
	return r.respond(discord.InteractionResponseTypeAutocompleteResult, discord.AutocompleteResult{Choices: choices})
}

var errNoInteractionsAPI = errors.New("slash: no REST client for interaction responses")

// dmAPI is the REST surface for Reply.IsDM sends.
type dmAPI interface {
	CreateDMChannel(userID snowflake.ID, opts ...rest.RequestOpt) (*discord.DMChannel, error)
	CreateMessage(channelID snowflake.ID, messageCreate discord.MessageCreate, opts ...rest.RequestOpt) (*discord.Message, error)
}

// Send dispatches a Reply slice to Discord. Pre: interaction has been deferred.
// All slash responses are ephemeral. Reply.IsDM=true triggers a real DM send
// (persistent in user's DM history) through dm, plus an ephemeral
// confirmation in-channel. First non-DM reply edits the deferred response;
// subsequent ones are ephemeral follow-ups.
//
// Replies carrying ImageURL (e.g. /area overview's static-map tile) or a raw
// Embed JSON blob are rendered as Discord embeds; long Text is chunked into
// 2000-byte pieces. Image bytes are downloaded server-side and attached as a
// multipart file so localhost/internal tileserver URLs still render in client.
func Send(r responder, dm dmAPI, userID string, replies []bot.Reply) error {
	firstInteractionUsed := false
	for _, rep := range replies {
		if rep.IsDM {
			if err := sendToDM(dm, userID, rep); err != nil {
				return err
			}
			if !firstInteractionUsed {
				confirm := "✅ Sent to DM"
				if err := r.editOriginal(discord.MessageUpdate{Content: &confirm}); err != nil {
					return err
				}
				firstInteractionUsed = true
			}
			continue
		}

		// Build the payload (text + embeds + files). When the reply has
		// an ImageURL, all the text rides in the embed's description so
		// it isn't doubled up as bare content alongside the image.
		payloads := buildReplyPayloads(rep)
		for _, p := range payloads {
			if !firstInteractionUsed {
				if err := r.editOriginal(p.update()); err != nil {
					return err
				}
				firstInteractionUsed = true
			} else {
				if err := r.followup(p.create()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// replyPayload is the per-message subset of fields we feed to either the
// edit of the deferred response or a follow-up.
type replyPayload struct {
	content string
	embeds  []discord.Embed
	files   []*discord.File
}

// update is the payload as an edit of the deferred response. Empty parts are
// left out so the edit doesn't clear them.
func (p replyPayload) update() discord.MessageUpdate {
	var m discord.MessageUpdate
	if p.content != "" {
		content := p.content
		m.Content = &content
	}
	if len(p.embeds) > 0 {
		embeds := p.embeds
		m.Embeds = &embeds
	}
	if len(p.files) > 0 {
		m.Files = p.files
	}
	return m
}

// create is the payload as an ephemeral follow-up.
func (p replyPayload) create() discord.MessageCreate {
	return discord.MessageCreate{
		Content: p.content,
		Embeds:  p.embeds,
		Files:   p.files,
		Flags:   discord.MessageFlagEphemeral,
	}
}

// buildReplyPayloads produces one or more payloads for a single bot.Reply.
// A plain-text reply chunks into multiple payloads when over Discord's
// 2000-char content limit. A reply with an ImageURL produces one payload
// (the image embed carries the text in its description). A reply with a
// raw Embed JSON blob produces one payload using that embed.
//
// Mirrors the text bot's discordbot/bot.go handling at the same Reply
// shape so /area overview, /track confirmation embeds, etc. render the
// same regardless of which surface the user invoked.
func buildReplyPayloads(r bot.Reply) []replyPayload {
	// ImageURL — download bytes + attach as multipart, with text in the
	// embed description. Falls back to a URL-only embed if download fails.
	if r.ImageURL != "" {
		embed := discord.Embed{}
		if r.Text != "" {
			embed.Description = r.Text
		}
		imageData, err := delivery.DownloadImage(http.DefaultClient, r.ImageURL)
		if err == nil {
			embed.Image = &discord.EmbedResource{URL: "attachment://map.png"}
			return []replyPayload{{
				embeds: []discord.Embed{embed},
				files: []*discord.File{{
					Name:   "map.png",
					Reader: bytes.NewReader(imageData),
				}},
			}}
		}
		log.Warnf("slash: download image %s: %v — falling back to URL embed", r.ImageURL, err)
		embed.Image = &discord.EmbedResource{URL: r.ImageURL}
		return []replyPayload{{embeds: []discord.Embed{embed}}}
	}

	// File attachment (e.g. a long !tracked list rendered to tracked.txt).
	// Text rides along as the message content next to the upload.
	if r.Attachment != nil {
		return []replyPayload{{
			content: r.Text,
			files: []*discord.File{{
				Name:   r.Attachment.Filename,
				Reader: bytes.NewReader(r.Attachment.Content),
			}},
		}}
	}

	// Raw Embed JSON (full Discord message shape: content/embed/embeds).
	if len(r.Embed) > 0 {
		if p, ok := parseEmbedJSON(r.Embed); ok {
			return []replyPayload{p}
		}
	}

	// Plain text — chunk to fit the 2000-char per-message limit.
	if r.Text == "" {
		return nil
	}
	chunks := splitReplyText(r.Text)
	out := make([]replyPayload, len(chunks))
	for i, chunk := range chunks {
		out[i] = replyPayload{content: chunk}
	}
	return out
}

// parseEmbedJSON decodes a Reply.Embed blob. Same accepted shapes as the
// text-bot handler: `content`, singular `embed`, and plural `embeds`.
func parseEmbedJSON(raw json.RawMessage) (replyPayload, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		log.Warnf("slash: parse embed JSON: %v", err)
		return replyPayload{}, false
	}
	var p replyPayload
	if c, ok := fields["content"]; ok {
		var content string
		_ = json.Unmarshal(c, &content)
		p.content = content
	}
	if e, ok := fields["embed"]; ok {
		if embed, ok := disgoutil.DecodeEmbed(e); ok {
			p.embeds = append(p.embeds, embed)
		}
	}
	if e, ok := fields["embeds"]; ok {
		if embeds, ok := disgoutil.DecodeEmbeds(e); ok {
			p.embeds = append(p.embeds, embeds...)
		}
	}
	if p.content == "" && len(p.embeds) == 0 {
		return replyPayload{}, false
	}
	return p, true
}

// sendToDM opens a DM channel with the invoking user and sends the reply
// text there. The caller is responsible for any ephemeral confirmation in
// the originating channel. A user ID that is not a snowflake fails with no
// request.
func sendToDM(dm dmAPI, userID string, r bot.Reply) error {
	uID, ok := disgoutil.ParseID(userID)
	if !ok {
		return fmt.Errorf("cannot resolve user for DM")
	}
	if dm == nil {
		return fmt.Errorf("open DM channel: no REST client")
	}
	ch, err := dm.CreateDMChannel(uID)
	if err != nil {
		return fmt.Errorf("open DM channel: %w", err)
	}
	if ch == nil {
		return fmt.Errorf("open DM channel: empty response")
	}
	_, err = dm.CreateMessage(ch.ID(), discord.MessageCreate{Content: r.Text})
	return err
}

// splitReplyText chunks text into pieces ≤2000 bytes (Discord's per-message
// content limit), preferring line boundaries via bot.SplitMessage.
func splitReplyText(text string) []string {
	return bot.SplitMessage(text, 2000)
}

// renderInitial is kept for backwards-compat with existing tests that
// pin the ephemeral-flag invariant. New code should call buildReplyPayloads.
func renderInitial(r bot.Reply) discord.MessageCreate {
	return discord.MessageCreate{
		Content: r.Text,
		Flags:   discord.MessageFlagEphemeral,
	}
}
