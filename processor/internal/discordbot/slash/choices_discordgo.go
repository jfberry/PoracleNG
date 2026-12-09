package slash

import (
	"github.com/bwmarrin/discordgo"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/autocomplete"
)

// choicesToDiscordgo converts Poracle autocomplete choices into the
// discordgo response shape. Removed with the discordgo bot in the disgo port.
func choicesToDiscordgo(in []autocomplete.Choice) []*discordgo.ApplicationCommandOptionChoice {
	if in == nil {
		return nil
	}
	out := make([]*discordgo.ApplicationCommandOptionChoice, len(in))
	for i, c := range in {
		out[i] = &discordgo.ApplicationCommandOptionChoice{Name: c.Label, Value: c.Value}
	}
	return out
}
