package mappers

import "github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"

// Tracked maps /tracked options to text tokens.
// /tracked has no options; always returns an empty token slice.
func Tracked(inv slashopt.Invocation) ([]string, error) {
	return nil, nil
}

func init() { registry["tracked"] = Tracked }
