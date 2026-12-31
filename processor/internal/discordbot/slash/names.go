package slash

import (
	"github.com/disgoorg/disgo/discord"
	log "github.com/sirupsen/logrus"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
	"github.com/pokemon/poracleng/processor/internal/i18n"
)

// An operator can rename a command, sub-command group, sub-command or option
// through the English slash.cmd.* / slash.opt.* keys (custom.en.json). Discord
// then sends the renamed base name back in every interaction, while the
// mappers and autocomplete routing look options up by their built-in English
// names. slashNames records, for every registered name, the built-in name it
// stands for, so an Invocation can be translated back before anything reads
// it (#376).
//
// Names only have to be unique within their parent, so the map is a tree:
// command → group → sub-command → option, each level keyed by the registered
// name.
type slashNames map[string]*nameNode

// nameNode is one registered command or option.
type nameNode struct {
	canon    string               // built-in English name
	children map[string]*nameNode // keyed by registered name
}

// buildSlashNames builds the definitions twice, once with the operator's
// bundle and once with an empty English translator (so every builder falls
// back to its built-in name), and pairs the two trees position by position.
// Only translations and the option set depend on the bundle's text, never the
// tree's shape, so the two builds line up.
func buildSlashNames(bundle *i18n.Bundle) slashNames {
	builtin := i18n.NewBundle()
	builtin.AddTranslator(i18n.NewTranslator("en", map[string]string{}))

	out := slashNames{}
	for _, key := range allCommandKeys() {
		canon := canonShortName(key)
		reg := buildCommandDef(bundle, key, canon)
		base := buildCommandDef(builtin, key, canon)
		if reg == nil || base == nil {
			continue
		}
		node := &nameNode{canon: canon}
		addOptionNames(node, key, reg.Options, base.Options)
		out[reg.Name] = node
	}
	return out
}

// addOptionNames adds one level of options under parent, recursing into
// sub-commands and groups.
func addOptionNames(parent *nameNode, key string, reg, base []discord.ApplicationCommandOption) {
	if len(reg) != len(base) {
		// Cannot happen while the builders only vary text with the bundle;
		// guard rather than pair the wrong options.
		log.Warnf("slash: %s option count differs between registered (%d) and built-in (%d) definitions; renamed options under it will not be recognised", key, len(reg), len(base))
		return
	}
	if len(reg) == 0 {
		return
	}
	parent.children = make(map[string]*nameNode, len(reg))
	for i, r := range reg {
		child := &nameNode{canon: base[i].OptionName()}
		switch ro := r.(type) {
		case discord.ApplicationCommandOptionSubCommand:
			if bo, ok := base[i].(discord.ApplicationCommandOptionSubCommand); ok {
				addOptionNames(child, key, ro.Options, bo.Options)
			}
		case discord.ApplicationCommandOptionSubCommandGroup:
			if bo, ok := base[i].(discord.ApplicationCommandOptionSubCommandGroup); ok {
				addOptionNames(child, key, subCommandsAsOptions(ro.Options), subCommandsAsOptions(bo.Options))
			}
		}
		parent.children[r.OptionName()] = child
	}
}

func subCommandsAsOptions(subs []discord.ApplicationCommandOptionSubCommand) []discord.ApplicationCommandOption {
	out := make([]discord.ApplicationCommandOption, len(subs))
	for i, s := range subs {
		out[i] = s
	}
	return out
}

// child returns the node registered as name under n, or nil.
func (n *nameNode) child(name string) *nameNode {
	if n == nil {
		return nil
	}
	return n.children[name]
}

// canonical returns the built-in name for a node, or name itself when the
// node is unknown (a stale registration, or a name never renamed).
func (n *nameNode) canonical(name string) string {
	if n == nil {
		return name
	}
	return n.canon
}

// canonicalize rewrites Command, Group, Sub, the option keys and Focused to
// their built-in names. Names it does not know are left as they are.
func (s slashNames) canonicalize(inv slashopt.Invocation) slashopt.Invocation {
	if len(s) == 0 {
		return inv
	}
	node := s[inv.Command]
	inv.Command = node.canonical(inv.Command)
	if inv.Group != "" {
		node = node.child(inv.Group)
		inv.Group = node.canonical(inv.Group)
	}
	if inv.Sub != "" {
		node = node.child(inv.Sub)
		inv.Sub = node.canonical(inv.Sub)
	}
	if node == nil {
		return inv
	}
	opts := make(map[string]slashopt.Value, len(inv.Options))
	for name, v := range inv.Options {
		opts[node.child(name).canonical(name)] = v
	}
	inv.Options = opts
	if inv.Focused != "" {
		inv.Focused = node.child(inv.Focused).canonical(inv.Focused)
	}
	return inv
}
