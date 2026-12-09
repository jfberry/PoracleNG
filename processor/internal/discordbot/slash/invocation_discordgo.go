package slash

import (
	"fmt"
	"sort"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// invocationFromDiscordgo flattens discordgo interaction data into an
// Invocation. It walks at most two levels (group -> sub -> leaves).
// Removed with the discordgo bot in the disgo port.
func invocationFromDiscordgo(data discordgo.ApplicationCommandInteractionData) slashopt.Invocation {
	inv := slashopt.Invocation{Command: data.Name, Options: map[string]slashopt.Value{}}
	opts := data.Options
	if len(opts) == 1 && opts[0] != nil && opts[0].Type == discordgo.ApplicationCommandOptionSubCommandGroup {
		inv.Group = opts[0].Name
		opts = opts[0].Options
	}
	if len(opts) == 1 && opts[0] != nil && opts[0].Type == discordgo.ApplicationCommandOptionSubCommand {
		inv.Sub = opts[0].Name
		opts = opts[0].Options
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		v := slashopt.Value{Type: slashopt.OptionType(opt.Type)}
		switch f := opt.Value.(type) {
		case string:
			v.Str = f
		case float64:
			v.Num = f
			if opt.Type == discordgo.ApplicationCommandOptionString || opt.Focused {
				v.Str = fmt.Sprint(f)
			}
		case bool:
			v.Bool = f
			if opt.Type == discordgo.ApplicationCommandOptionString || opt.Focused {
				v.Str = fmt.Sprint(f)
			}
		case nil:
		default:
			v.Str = fmt.Sprint(f)
		}
		if opt.Focused {
			inv.Focused = opt.Name
		}
		inv.Options[opt.Name] = v
	}
	return inv
}

// formatInvocation reconstructs the slash command the user typed for the
// DM log, e.g. "/info pokemon name:pikachu". Leaf options are sorted by
// name so the output is deterministic.
func formatInvocation(inv slashopt.Invocation) string {
	var sb strings.Builder
	sb.WriteByte('/')
	sb.WriteString(inv.Command)
	if inv.Group != "" {
		sb.WriteByte(' ')
		sb.WriteString(inv.Group)
	}
	if inv.Sub != "" {
		sb.WriteByte(' ')
		sb.WriteString(inv.Sub)
	}
	names := make([]string, 0, len(inv.Options))
	for n := range inv.Options {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		v := inv.Options[n]
		sb.WriteByte(' ')
		sb.WriteString(n)
		sb.WriteByte(':')
		switch v.Type {
		case slashopt.OptionInteger:
			if v.Str != "" {
				sb.WriteString(v.Str)
			} else {
				fmt.Fprintf(&sb, "%v", v.Num)
			}
		case slashopt.OptionBoolean:
			if v.Str != "" {
				sb.WriteString(v.Str)
			} else {
				fmt.Fprintf(&sb, "%v", v.Bool)
			}
		default:
			sb.WriteString(v.Str)
		}
	}
	return sb.String()
}
