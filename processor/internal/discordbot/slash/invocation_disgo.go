package slash

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/disgoorg/disgo/discord"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// invocationFromDisgo flattens slash command interaction data into an
// Invocation. disgo has already lifted the sub-command group and sub-command
// out of the option tree, leaving the leaf options keyed by name.
func invocationFromDisgo(data discord.SlashCommandInteractionData) slashopt.Invocation {
	opts := make([]leafOption, 0, len(data.Options))
	for _, o := range data.Options {
		opts = append(opts, leafOption{name: o.Name, typ: o.Type, value: o.Value})
	}
	return buildInvocation(data.CommandName(), data.SubCommandGroupName, data.SubCommandName, opts)
}

// invocationFromDisgoAutocomplete is invocationFromDisgo for autocomplete
// data, which also marks the focused option.
func invocationFromDisgoAutocomplete(data discord.AutocompleteInteractionData) slashopt.Invocation {
	opts := make([]leafOption, 0, len(data.Options))
	for _, o := range data.Options {
		opts = append(opts, leafOption{name: o.Name, typ: o.Type, value: o.Value, focused: o.Focused})
	}
	return buildInvocation(data.CommandName, data.SubCommandGroupName, data.SubCommandName, opts)
}

// leafOption is one leaf option with its raw JSON value.
type leafOption struct {
	name    string
	typ     discord.ApplicationCommandOptionType
	value   json.RawMessage
	focused bool
}

// buildInvocation decodes the leaf values the way Discord sends them: a JSON
// string, number or boolean. A focused option carries the partial text the
// user typed, which for a numeric option can be a string ("12") or a number;
// either way it ends up in Str so autocomplete can read it.
func buildInvocation(command string, group, sub *string, opts []leafOption) slashopt.Invocation {
	inv := slashopt.Invocation{Command: command, Options: map[string]slashopt.Value{}}
	if group != nil {
		inv.Group = *group
	}
	if sub != nil {
		inv.Sub = *sub
	}
	for _, opt := range opts {
		v := slashopt.Value{Type: slashopt.OptionType(opt.typ)}
		var raw any
		if len(opt.value) > 0 {
			if err := json.Unmarshal(opt.value, &raw); err != nil {
				raw = nil
			}
		}
		textual := opt.typ == discord.ApplicationCommandOptionTypeString || opt.focused
		switch f := raw.(type) {
		case string:
			v.Str = f
		case float64:
			v.Num = f
			if textual {
				v.Str = fmt.Sprint(f)
			}
		case bool:
			v.Bool = f
			if textual {
				v.Str = fmt.Sprint(f)
			}
		case nil:
		default:
			v.Str = fmt.Sprint(f)
		}
		if opt.focused {
			inv.Focused = opt.name
		}
		inv.Options[opt.name] = v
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
