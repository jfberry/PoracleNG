package mappers

import (
	"strings"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// Language maps /language options to text tokens.
// Optional "code" string option becomes a single positional token,
// lower-cased so locale codes match regardless of how the user typed
// them (Discord choices already lower-case the value, but a manually
// typed value from a renamed option must be normalised).
func Language(inv slashopt.Invocation) ([]string, error) {
	o := inv.Options
	if v, ok := o["code"]; ok && v.String() != "" {
		return []string{strings.ToLower(v.String())}, nil
	}
	return nil, nil
}

func init() { registry["language"] = Language }
