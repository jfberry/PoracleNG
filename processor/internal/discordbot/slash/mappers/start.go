package mappers

import "github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"

// Start maps /start to its empty-token text-command form.
// /start takes no options — it resumes alert delivery for the invoker.
func Start(inv slashopt.Invocation) ([]string, error) {
	return nil, nil
}

// Stop maps /stop similarly — pauses alert delivery, no options.
func Stop(inv slashopt.Invocation) ([]string, error) {
	return nil, nil
}

func init() {
	registry["start"] = Start
	registry["stop"] = Stop
}
