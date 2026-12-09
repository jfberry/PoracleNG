package mappers

import (
	"fmt"
	"strings"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// Maxbattle maps /maxbattle options to text-command tokens.
//
// Options:
//
//	pokemon   (string, required, autocomplete) — pokemon name/ID
//	level     (int, choices)                   — battle level 1..6
//	gmax      (bool)                            — gigantamax only
//	distance  (int)                            — alert radius in metres
//	clean     (bool)                            — auto-delete on expiry
//	template  (string, autocomplete)           — DTS template name
//
// The bot's !maxbattle accepts either a pokemon name OR a level (via
// `level<N>`); the slash form lets users combine both — the bot will
// then treat the pokemon as primary and the level as a redundant filter,
// which matches the more lenient text behavior.
func Maxbattle(inv slashopt.Invocation) ([]string, error) {
	o := inv.Options

	pokemon := strings.ToLower(getString(o["pokemon"]))
	if pokemon == "" {
		return nil, &MapperError{Key: "error.slash.maxbattle.no_pokemon"}
	}

	tokens := []string{pokemon}
	if v, ok := o["level"]; ok && v.Int() > 0 {
		tokens = append(tokens, fmt.Sprintf("level%d", v.Int()))
	}
	if v, ok := o["gmax"]; ok && v.Bool {
		tokens = append(tokens, "gmax")
	}
	appendCommonTail(&tokens, o)
	return tokens, nil
}

func init() { registry["maxbattle"] = Maxbattle }
