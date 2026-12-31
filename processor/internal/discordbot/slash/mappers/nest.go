package mappers

import (
	"fmt"
	"strings"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// Nest maps /nest options to text-command tokens.
//
// Options:
//
//	pokemon        (string, required, autocomplete) — pokemon name/ID
//	min_spawn_avg  (int)                            — minimum spawn average per hour
//	distance       (int)                            — alert radius in metres
//	clean          (bool)                            — auto-delete on expiry
//	template       (string, autocomplete)           — DTS template name
//
// min_spawn_avg emits the `minspawn<N>` prefix token consumed by
// `arg.prefix.minspawn` in argmatch.go (not `t<N>` — the bot's `t` prefix
// is reserved for other ranges).
func Nest(inv slashopt.Invocation) ([]string, error) {
	o := inv.Options

	pokemon := strings.ToLower(getString(o["pokemon"]))
	if pokemon == "" {
		return nil, &MapperError{Key: "error.slash.nest.no_pokemon"}
	}

	tokens := []string{pokemon}
	if v, ok := o["min_spawn_avg"]; ok && v.Int() > 0 {
		tokens = append(tokens, fmt.Sprintf("minspawn%d", v.Int()))
	}
	appendCommonTail(&tokens, o)
	return tokens, nil
}

func init() { registry["nest"] = Nest }
