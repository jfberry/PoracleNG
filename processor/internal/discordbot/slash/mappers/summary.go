package mappers

import (
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// Summary maps /summary sub-command-group invocations to the text-command
// tokens read by SummaryCommand in processor/internal/bot/commands/summary.go.
//
// The text grammar is `!summary <alertType> [settime <times>|cleartime|now]`
// where the bare `<alertType>` form (no further action) renders the
// current schedule and buffer count.
//
// Slash structure:
//
//	/summary
//	  <alertType>             ← sub-command group (today: only `quest`)
//	    show                  ← bare-alertType status
//	    settime <times>       ← set schedule
//	    cleartime             ← clear schedule
//	    now                   ← force-dispatch buffer
//
// Token emission:
//
//	show       → [alertType]
//	settime    → [alertType, "settime", <times>]
//	cleartime  → [alertType, "cleartime"]
//	now        → [alertType, "now"]
//
// The text bot does an English-fallback lookup against `arg.settime`,
// `arg.cleartime`, and `arg.now` (see commands/summary.go), so emitting the
// canonical English tokens here works regardless of the user's language.
func Summary(inv slashopt.Invocation) ([]string, error) {
	if inv.Group == "" {
		return nil, &MapperError{Key: "error.slash.summary.no_alert_type"}
	}
	alertType := inv.Group

	if inv.Sub == "" {
		return nil, &MapperError{Key: "error.slash.summary.no_action"}
	}

	switch inv.Sub {
	case "show":
		return []string{alertType}, nil
	case "settime":
		times := inv.String("times")
		if times == "" {
			return nil, &MapperError{Key: "error.slash.summary.no_times"}
		}
		return []string{alertType, "settime", times}, nil
	case "cleartime":
		return []string{alertType, "cleartime"}, nil
	case "now":
		return []string{alertType, "now"}, nil
	}
	return nil, &MapperError{Key: "error.slash.summary.unknown_action"}
}

func init() { registry["summary"] = Summary }
