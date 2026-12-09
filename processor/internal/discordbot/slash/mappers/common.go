package mappers

import (
	"fmt"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// getString reads the string value of an option, returning "" when absent.
func getString(v slashopt.Value) string {
	return v.String()
}

// appendDistance emits a "d<N>" token for positive distance values. Silently
// skips zero/negative or nil options so the default ("no distance specified")
// behavior matches the text-command grammar.
func appendDistance(tokens *[]string, opt slashopt.Value) {
	if opt.Int() <= 0 {
		return
	}
	*tokens = append(*tokens, fmt.Sprintf("d%d", opt.Int()))
}

// teamNameForValue maps the Discord choice integer for the "team" option to
// the canonical English team keyword consumed by the text-command parser.
//
// Team IDs come from processor/internal/bot/argmatch.go and match the in-game
// numeric IDs: 0=harmony, 1=mystic, 2=valor, 3=instinct. We expose all four as
// positive choices on slash commands (no "any" sentinel — omitting the option
// is how a user expresses "any team").
func teamNameForValue(v int) string {
	switch v {
	case 0:
		return "harmony"
	case 1:
		return "mystic"
	case 2:
		return "valor"
	case 3:
		return "instinct"
	}
	return ""
}

// emitFlag returns keyword when opt represents an "on" value, otherwise "".
//
// Supports two option shapes so a mapper can switch the underlying option
// type (Boolean ↔ String-with-single-Choice) without changing call sites:
//
//   - OptionString: non-empty StringValue → on. This is
//     the single-click "Yes" pattern (`{Choices: [{Name: "Yes", Value: "yes"}]}`),
//     where picking the option auto-fills the only choice.
//   - ApplicationCommandOptionBoolean: BoolValue() == true → on. Legacy
//     two-click pattern, retained so a future revert is one definition flip.
//
// Other types (Integer, etc.) return "" — emitFlag is intentionally narrow.
func emitFlag(opt slashopt.Value, keyword string) string {
	switch opt.Type {
	case slashopt.OptionString:
		if opt.String() != "" {
			return keyword
		}
	case slashopt.OptionBoolean:
		if opt.Bool {
			return keyword
		}
	}
	return ""
}

// appendCommonTail emits the distance / clean / edit / template / location / areas
// tokens that every tracking-style mapper accepts as its tail. Equivalent
// to the inline block
//
//	appendDistance(&tokens, o["distance"])
//	if tok := emitFlag(o["clean"], "clean"); tok != "" {
//	    tokens = append(tokens, tok)
//	}
//	if v, ok := o["template"]; ok && v.String() != "" {
//	    tokens = append(tokens, "template:"+v.String())
//	}
//	appendLocationArea(&tokens, o)
//
// Mappers with extra interleaved options (e.g. /quest's `summary` between
// `clean` and `template`) emit those inline rather than using this helper
// but must still call appendLocationArea themselves.
func appendCommonTail(tokens *[]string, o map[string]slashopt.Value) {
	appendDistance(tokens, o["distance"])
	if tok := emitFlag(o["clean"], "clean"); tok != "" {
		*tokens = append(*tokens, tok)
	}
	// Only edit-capable commands (track, raid, egg, lure) define this option.
	if tok := emitFlag(o["edit"], "edit"); tok != "" {
		*tokens = append(*tokens, tok)
	}
	if v, ok := o["template"]; ok && v.String() != "" {
		*tokens = append(*tokens, "template:"+v.String())
	}
	appendLocationArea(tokens, o)
}

// fortTypeName maps the /fort fort_type choice integer to the canonical
// English fort-type keyword expected by the text bot. Values are aligned
// with the strings the bot's arg matcher accepts (`pokestop` / `gym` /
// `station` / `everything`).
func fortTypeName(v int) string {
	switch v {
	case 0:
		return "pokestop"
	case 1:
		return "gym"
	case 2:
		return "station"
	case 3:
		return "everything"
	}
	return ""
}

// appendLocationArea emits `location:<name>` and `area:<value>` tokens for
// the shared tracker options. Non-empty location values pass through
// unchanged to the text-command parser's `location:` keyword. The `areas`
// option accepts a comma-separated string that the text parser already
// handles as a single `area:X,Y` token.
func appendLocationArea(tokens *[]string, o map[string]slashopt.Value) {
	if v, ok := o["location"]; ok && v.String() != "" {
		*tokens = append(*tokens, "location:"+v.String())
	}
	if v, ok := o["areas"]; ok && v.String() != "" {
		*tokens = append(*tokens, "area:"+v.String())
	}
}
