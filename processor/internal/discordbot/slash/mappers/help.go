package mappers

import (
	"strings"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// Help maps /help options to text tokens.
// Optional "topic" string option becomes a single positional token,
// lower-cased for consistent matching by the text-command parser.
func Help(inv slashopt.Invocation) ([]string, error) {
	o := inv.Options
	if v, ok := o["topic"]; ok && v.String() != "" {
		return []string{strings.ToLower(v.String())}, nil
	}
	return nil, nil
}

func init() { registry["help"] = Help }
