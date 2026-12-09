package discordbot

import (
	"fmt"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/discordbot/disgoutil"
)

func (b *Bot) handleIDExport(m *discordgo.MessageCreate, args []string) {
	if !bot.IsAdmin(b.Cfg, "discord", m.Author.ID) {
		return
	}

	guildID := m.GuildID

	// Support guild<id> arg override
	if override := parseGuildArg(args); override != "" {
		guildID = override
	}

	if guildID == "" {
		_, _ = b.sendText(m.ChannelID, "No guild has been set, either execute inside a channel or specify guild<id>")
		return
	}

	// Fetch guild to validate access
	// An unparseable guild<id> is "not found", same as a REST miss.
	var guild *discord.RestGuild
	ids, err := parseIDs(guildID)
	if err == nil {
		guild, err = b.rest.GetGuild(ids[0], false)
	}
	if err != nil {
		log.Warnf("discord bot: fetch guild %s: %v", guildID, err)
		_, _ = b.sendText(m.ChannelID, "I was not able to retrieve that guild")
		return
	}
	gID := ids[0]

	var sb strings.Builder

	// Emojis — match alerter format: "name":"<:name:id>" or "<a:name:id>" for animated
	emojis, err := b.rest.GetEmojis(gID)
	if err != nil {
		log.Warnf("discord bot: fetch emojis for guild %s: %v", guildID, err)
	}
	for _, e := range emojis {
		prefix := ""
		if e.Animated {
			prefix = "a"
		}
		fmt.Fprintf(&sb, "  \"%s\":\"<%s:%s:%s>\"\n", e.Name, prefix, e.Name, disgoutil.IDString(e.ID))
	}

	sb.WriteString("\n\n")

	// Roles
	roles := guild.Roles
	if roles == nil {
		roles, err = b.rest.GetRoles(gID)
		if err != nil {
			log.Warnf("discord bot: fetch roles for guild %s: %v", guildID, err)
		}
	}
	for _, r := range roles {
		fmt.Fprintf(&sb, "  \"%s\":\"%s\"\n", r.Name, disgoutil.IDString(r.ID))
	}

	_, err = b.sendMessage(m.ChannelID, discord.MessageCreate{
		Content: "Here's your guild ids!",
		Files: []*discord.File{{
			Name:   "id.txt",
			Reader: strings.NewReader(sb.String()),
		}},
	})
	if err != nil {
		log.Warnf("discord bot: send id export: %v", err)
		_, _ = b.sendText(m.ChannelID, "Failed to send id export, check logs")
	}
}
