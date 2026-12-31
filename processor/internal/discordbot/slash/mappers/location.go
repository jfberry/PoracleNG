package mappers

import (
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// Location maps /location sub-command invocations to the text-command tokens
// read by LocationCommand in processor/internal/bot/commands/location.go.
//
// Sub-commands:
//
//	add <name> <place>     → ["add", name, place]   (geocoding done by text cmd)
//	list                   → ["list"]
//	show <name>            → ["show", name]
//	remove <name>          → ["remove", name]
//	set-default <place>    → [place]                (bare !location <place> sets default)
//	remove-default         → ["remove", "default"]
func Location(inv slashopt.Invocation) ([]string, error) {
	if inv.Sub == "" {
		return nil, &MapperError{Key: "error.slash.location.no_subcommand"}
	}
	switch inv.Sub {
	case "add":
		name := inv.String("name")
		place := inv.String("place")
		if name == "" {
			return nil, &MapperError{Key: "error.slash.location.no_name"}
		}
		if place == "" {
			return nil, &MapperError{Key: "error.slash.location.empty"}
		}
		return []string{"add", name, place}, nil
	case "list":
		return []string{"list"}, nil
	case "show":
		name := inv.String("name")
		if name == "" {
			return nil, &MapperError{Key: "error.slash.location.no_name"}
		}
		return []string{"show", name}, nil
	case "remove":
		name := inv.String("name")
		if name == "" {
			return nil, &MapperError{Key: "error.slash.location.no_name"}
		}
		return []string{"remove", name}, nil
	case "set-default":
		place := inv.String("place")
		if place == "" {
			return nil, &MapperError{Key: "error.slash.location.empty"}
		}
		// The bare !location <place> form sets the default — translate to that.
		return []string{place}, nil
	case "remove-default":
		return []string{"remove", "default"}, nil
	}
	return nil, &MapperError{Key: "error.slash.location.unknown_subcommand"}
}

func init() { registry["location"] = Location }
