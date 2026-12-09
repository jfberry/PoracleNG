package discordbot

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

// userRe matches user<id>, user:id, or userid (case-insensitive).
var userRe = regexp.MustCompile(`(?i)^user[:<]?(\S+?)>?$`)

func (b *Bot) handleRole(m *discordgo.MessageCreate, args []string) {
	isDM := m.GuildID == ""
	isAdmin := bot.IsAdmin(b.Cfg, "discord", m.Author.ID)

	if !isAdmin && !isDM {
		_, _ = b.sendText(m.ChannelID,
			b.Translations.For(b.Cfg.General.Locale).T("msg.dm_only"))
		return
	}

	if len(b.Cfg.Discord.RoleSubscriptions) == 0 {
		_ = b.react(m.ChannelID, m.ID, "🙅")
		return
	}

	// Determine target user ID
	targetID := m.Author.ID
	if isAdmin {
		for _, arg := range args {
			if match := userRe.FindStringSubmatch(arg); match != nil {
				targetID = match[1]
			}
		}
	}

	// Check user is registered and not admin-disabled
	var adminDisable int
	err := b.DB.Get(&adminDisable, `SELECT admin_disable FROM humans WHERE id = ? LIMIT 1`, targetID)
	if err != nil || adminDisable != 0 {
		_ = b.react(m.ChannelID, m.ID, "🙅")
		return
	}

	// Get user language
	userLang, _, _, _, _ := bot.LookupUserStateFromStore(b.Humans, targetID, b.Cfg.General.Locale)
	tr := b.Translations.For(userLang)

	// Filter out user override args for subcommand detection
	var filteredArgs []string
	for _, arg := range args {
		if userRe.MatchString(arg) {
			continue
		}
		filteredArgs = append(filteredArgs, arg)
	}

	subcommand := ""
	if len(filteredArgs) > 0 {
		subcommand = filteredArgs[0]
	}

	roleSubMap := b.Cfg.Discord.RoleSubscriptionMap()

	switch subcommand {
	case "", "list":
		b.handleRoleList(m, targetID, roleSubMap, tr, false)
	case "membership":
		b.handleRoleList(m, targetID, roleSubMap, tr, true)
	case "add":
		b.handleRoleToggle(m, targetID, filteredArgs[1:], roleSubMap, tr, true)
	case "remove":
		b.handleRoleToggle(m, targetID, filteredArgs[1:], roleSubMap, tr, false)
	default:
		prefix := b.Cfg.Discord.Prefix
		if prefix == "" {
			prefix = "!"
		}
		_, _ = b.sendText(m.ChannelID,
			tr.Tf("msg.role.usage", prefix))
	}
}

func (b *Bot) handleRoleList(m *discordgo.MessageCreate,
	targetID string, roleSubMap map[string]config.RoleSubscriptionEntry,
	tr interface {
		T(string) string
		Tf(string, ...any) string
	},
	membershipOnly bool) {

	guilds, _ := discordroles.ListUserRolesAcrossGuilds(b.newRolesClient(), roleSubMap, targetID)

	var sb strings.Builder
	if membershipOnly {
		sb.WriteString(tr.T("msg.role.your_roles"))
	} else {
		sb.WriteString(tr.T("msg.role.available"))
	}
	sb.WriteString(":\n")

	for _, guild := range guilds {
		fmt.Fprintf(&sb, "**%s**\n", guild.Name)

		// Exclusive role sets
		for _, exSet := range guild.Roles.Exclusive {
			for _, role := range exSet {
				if membershipOnly && !role.Set {
					continue
				}
				displayName := strings.ReplaceAll(role.Description, " ", "_")
				if role.Set {
					fmt.Fprintf(&sb, "   %s  ☑️\n", displayName)
				} else {
					fmt.Fprintf(&sb, "   %s\n", displayName)
				}
			}
			if !membershipOnly {
				sb.WriteByte('\n')
			}
		}

		// General roles
		for _, role := range guild.Roles.General {
			if membershipOnly && !role.Set {
				continue
			}
			displayName := strings.ReplaceAll(role.Description, " ", "_")
			if role.Set {
				fmt.Fprintf(&sb, "   %s  ☑️\n", displayName)
			} else {
				fmt.Fprintf(&sb, "   %s\n", displayName)
			}
		}
		sb.WriteByte('\n')
	}

	text := sb.String()

	targetChannel := m.ChannelID

	if len(text) > 2000 {
		// Send as file attachment
		_, _ = b.sendMessage(targetChannel, discord.MessageCreate{
			Content: "Role List",
			Files: []*discord.File{{
				Name:   "rolelist.txt",
				Reader: strings.NewReader(text),
			}},
		})
		return
	}
	_, _ = b.sendText(targetChannel, text)
}

func (b *Bot) handleRoleToggle(m *discordgo.MessageCreate,
	targetID string, roleArgs []string,
	roleSubMap map[string]config.RoleSubscriptionEntry,
	tr interface {
		T(string) string
		Tf(string, ...any) string
	},
	set bool) {

	roles := b.newRolesClient()
	for _, roleArg := range roleArgs {
		// Skip user override args
		if userRe.MatchString(roleArg) {
			continue
		}

		roleName := strings.ToLower(roleArg)
		found := false

		for guildID, entry := range roleSubMap {
			_, err := roles.Guild(guildID)
			if err != nil {
				log.Warnf("discord bot: fetch guild %s for role toggle: %v", guildID, err)
				continue
			}

			member, err := roles.GuildMember(guildID, targetID)
			if err != nil {
				log.Warnf("discord bot: fetch member %s in guild %s: %v", targetID, guildID, err)
				continue
			}

			memberRoles := make(map[string]bool)
			for _, r := range member.Roles {
				memberRoles[r] = true
			}

			// Check general roles
			for desc, roleID := range entry.Roles {
				if strings.ToLower(strings.ReplaceAll(desc, "_", " ")) == roleName {
					found = true
					if set {
						if err := roles.GuildMemberRoleAdd(guildID, targetID, roleID); err != nil {
							log.Warnf("discord bot: add role %s to %s: %v", desc, targetID, err)
							_, _ = b.sendText(m.ChannelID,
								fmt.Sprintf("Failed to add role %s — check bot permissions", desc))
						} else {
							_, _ = b.sendText(m.ChannelID,
								tr.Tf("msg.role.granted", desc))
						}
					} else {
						if err := roles.GuildMemberRoleRemove(guildID, targetID, roleID); err != nil {
							log.Warnf("discord bot: remove role %s from %s: %v", desc, targetID, err)
							_, _ = b.sendText(m.ChannelID,
								fmt.Sprintf("Failed to remove role %s — check bot permissions", desc))
						} else {
							_, _ = b.sendText(m.ChannelID,
								tr.Tf("msg.role.removed", desc))
						}
					}
				}
			}

			// Check exclusive role sets
			for _, exSet := range entry.ExclusiveRoles {
				for desc, roleID := range exSet {
					if strings.ToLower(strings.ReplaceAll(desc, "_", " ")) == roleName {
						found = true
						if set {
							// Add this role and remove others in the same exclusive set
							for otherDesc, otherRoleID := range exSet {
								if otherRoleID == roleID {
									if err := roles.GuildMemberRoleAdd(guildID, targetID, roleID); err != nil {
										log.Warnf("discord bot: add exclusive role %s to %s: %v", desc, targetID, err)
										_, _ = b.sendText(m.ChannelID,
											fmt.Sprintf("Failed to add role %s — check bot permissions", otherDesc))
									} else {
										_, _ = b.sendText(m.ChannelID,
											tr.Tf("msg.role.granted", otherDesc))
									}
								} else if memberRoles[otherRoleID] {
									if err := roles.GuildMemberRoleRemove(guildID, targetID, otherRoleID); err != nil {
										log.Warnf("discord bot: remove exclusive role %s from %s: %v", otherDesc, targetID, err)
									} else {
										_, _ = b.sendText(m.ChannelID,
											tr.Tf("msg.role.removed", otherDesc))
									}
								}
							}
						} else {
							if err := roles.GuildMemberRoleRemove(guildID, targetID, roleID); err != nil {
								log.Warnf("discord bot: remove role %s from %s: %v", desc, targetID, err)
							} else {
								_, _ = b.sendText(m.ChannelID,
									tr.Tf("msg.role.removed", desc))
							}
						}
					}
				}
			}
		}

		if !found {
			_, _ = b.sendText(m.ChannelID,
				tr.Tf("msg.role.unknown", roleArg))
		}
	}
}
