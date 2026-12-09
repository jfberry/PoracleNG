package discordbot

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
	"github.com/pokemon/poracleng/processor/internal/uicons"
)

// handleEmoji handles the !poracle-emoji text command (Discord-specific
// gateway path). Forwards to RunEmojiOperation and emits each reply directly
// so progress streams as the upload runs.
func (b *Bot) handleEmoji(m *discordgo.MessageCreate, args []string) {
	if !bot.IsAdmin(b.Cfg, "discord", m.Author.ID) {
		_ = b.react(m.ChannelID, m.ID, "🙅")
		return
	}

	guildID := m.GuildID
	if guildID == "" {
		// Check for guild<id> override
		if gid := parseGuildArg(args); gid != "" {
			guildID = gid
		}
	}

	upload := false
	overwrite := false
	for _, arg := range args {
		if arg == "upload" {
			upload = true
		}
		if arg == "overwrite" {
			overwrite = true
		}
	}

	for _, reply := range b.RunEmojiOperation(m.ChannelID, guildID, upload, overwrite) {
		b.sendOneReply(m, reply)
	}
}

// RunEmojiOperation is the shared core for both `!poracle-emoji` and
// `!poracle-admin emoji upload` / `discord-config`. It streams progress
// messages directly to the channel over REST as work proceeds (uploads
// take a while), and returns the final reply slice (the emoji.json
// attachment, or any setup errors).
//
//   - upload=false → just generate emoji.json from current guild state, no API writes.
//   - upload=true  → pull icons from the uicons repository and create missing emojis.
//   - overwrite=true (with upload) → delete + re-upload existing emojis.
func (b *Bot) RunEmojiOperation(channelID, guildID string, upload, overwrite bool) []bot.Reply {
	if guildID == "" {
		return []bot.Reply{{Text: "No guild has been set, either execute inside a channel or specify guild<id>"}}
	}

	imgURL := b.Cfg.General.ImgURL
	if imgURL == "" {
		return []bot.Reply{{Text: "No img_url configured"}}
	}

	if !isUiconsRepository(imgURL) {
		return []bot.Reply{{Text: "Currently configured img_url is not a uicons repository"}}
	}

	if b.rest == nil {
		return []bot.Reply{{Text: "Discord session not available"}}
	}
	// A guild ID that isn't a snowflake is "not found", reported like a
	// failed emoji load, with no request made.
	ids, err := parseIDs(guildID)
	if err != nil {
		return []bot.Reply{{Text: fmt.Sprintf("Failed to load guild emojis: %v", err)}}
	}
	gid := ids[0]

	// Create a temporary Uicons instance to resolve icon URLs.
	icons := uicons.New(imgURL, "png")

	existingEmojis, err := b.rest.GetEmojis(gid)
	if err != nil {
		return []bot.Reply{{Text: fmt.Sprintf("Failed to load guild emojis: %v", err)}}
	}
	emojiMap := make(map[string]discord.Emoji, len(existingEmojis))
	for _, e := range existingEmojis {
		emojiMap[e.Name] = e
	}

	if upload {
		_, _ = b.sendText(channelID, "Beginning upload of emojis, this may take a little while. Don't run a second time unless you are told it is finished!")
	}

	poracleEmoji := make(map[string]emojiInfo)
	client := &http.Client{Timeout: 15 * time.Second}

	// Helper to upload/register a single emoji.
	setEmoji := func(url, name string) {
		discordName := "poracle_" + strings.ReplaceAll(name, "-", "_")

		if upload && url != "" && !strings.HasSuffix(url, "/0.png") {
			if existing, ok := emojiMap[discordName]; ok && overwrite {
				if err := b.rest.DeleteEmoji(gid, existing.ID); err != nil {
					log.Warnf("discord bot: delete emoji %s: %v", discordName, err)
				}
				delete(emojiMap, discordName)
			}

			if _, exists := emojiMap[discordName]; !exists {
				_, _ = b.sendText(channelID, fmt.Sprintf("Uploading %s from %s", discordName, url))

				imageData, err := downloadImage(client, url)
				if err != nil {
					log.Warnf("discord bot: download emoji %s from %s: %v", discordName, url, err)
					_, _ = b.sendText(channelID, fmt.Sprintf("Failed to download %s", discordName))
					return
				}

				emoji, err := b.rest.CreateEmoji(gid, discord.EmojiCreate{
					Name:  discordName,
					Image: *discord.NewIconRaw(discord.IconTypePNG, imageData),
				})
				if err != nil {
					log.Warnf("discord bot: create emoji %s: %v", discordName, err)
					_, _ = b.sendText(channelID, fmt.Sprintf("Failed to upload %s: %v", discordName, err))
					return
				}
				if emoji == nil {
					log.Warnf("discord bot: create emoji %s: empty response", discordName)
					return
				}
				emojiMap[discordName] = *emoji

				// Rate limit: Discord has a limit on emoji creation.
				time.Sleep(1 * time.Second)
			}
		} else if url != "" && strings.HasSuffix(url, "/0.png") {
			_, _ = b.sendText(channelID, fmt.Sprintf("Repository does not have a suitable emoji for %s", discordName))
		}

		if e, ok := emojiMap[discordName]; ok {
			poracleEmoji[name] = emojiInfo{name: discordName, id: disgoutil.IDString(e.ID)}
		}
	}

	// Types
	if b.GameData != nil && b.GameData.Util != nil {
		for _, typInfo := range b.GameData.Util.Types {
			if typInfo.Emoji != "" {
				url := ""
				if upload {
					url = icons.TypeIcon(typInfo.ID)
				}
				setEmoji(url, typInfo.Emoji)
			}
		}

		// Weather
		for weatherID, weatherInfo := range b.GameData.Util.Weather {
			if weatherInfo.Emoji != "" {
				url := ""
				if upload {
					url = icons.WeatherIcon(weatherID)
				}
				setEmoji(url, weatherInfo.Emoji)
			}
		}

		// Lures
		for lureID, lureInfo := range b.GameData.Util.Lures {
			if lureInfo.Emoji != "" {
				url := ""
				if upload {
					url = icons.RewardItemIcon(lureID, 0)
				}
				setEmoji(url, lureInfo.Emoji)
			}
		}

		// Teams
		for teamID, teamInfo := range b.GameData.Util.Teams {
			if teamInfo.Emoji != "" {
				url := ""
				if upload {
					url = icons.TeamIcon(teamID)
				}
				setEmoji(url, teamInfo.Emoji)
			}
		}
	}

	// Generate emoji.json content.
	var sb strings.Builder
	sb.WriteString("{\n  \"discord\": {")
	first := true
	for poracleName, details := range poracleEmoji {
		if first {
			first = false
		} else {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, "\n    \"%s\":\"<:%s:%s>\"", poracleName, details.name, details.id)
	}
	sb.WriteString("\n  }\n}\n")

	return []bot.Reply{{
		Text: "Here's a nice new emoji.json for you!",
		Attachment: &bot.Attachment{
			Filename: "emoji.json",
			Content:  []byte(sb.String()),
		},
	}}
}

// sendOneReply emits one bot.Reply, an attachment referencing the
// triggering message. Used by handleEmoji to forward the RunEmojiOperation
// reply slice to the channel.
func (b *Bot) sendOneReply(m *discordgo.MessageCreate, reply bot.Reply) {
	if reply.Attachment != nil {
		_, err := b.sendMessage(m.ChannelID, discord.MessageCreate{
			Content:          reply.Text,
			MessageReference: replyReference(m.ID, m.ChannelID, m.GuildID),
			Files: []*discord.File{{
				Name:   reply.Attachment.Filename,
				Reader: bytes.NewReader(reply.Attachment.Content),
			}},
		})
		if err != nil {
			log.Warnf("discord bot: send emoji.json: %v", err)
		}
		return
	}
	if reply.Text != "" {
		_, _ = b.sendText(m.ChannelID, reply.Text)
	}
}

type emojiInfo struct {
	name string
	id   string
}

// isUiconsRepository checks if the URL hosts a uicons-compatible repository
// by requesting its index.json.
func isUiconsRepository(url string) bool {
	url = strings.TrimRight(url, "/")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url + "/index.json")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// downloadImage downloads an image from a URL and returns the raw bytes.
func downloadImage(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}

	// Limit read to 256KB (Discord emoji size limit).
	return io.ReadAll(io.LimitReader(resp.Body, 256*1024))
}
