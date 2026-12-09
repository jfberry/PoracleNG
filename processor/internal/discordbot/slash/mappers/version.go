package mappers

import "github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"

// Version maps /version options to text tokens.
// /version has no options; always returns an empty token slice.
func Version(inv slashopt.Invocation) ([]string, error) {
	return nil, nil
}
