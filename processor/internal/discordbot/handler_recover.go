package discordbot

import (
	"runtime/debug"

	log "github.com/sirupsen/logrus"
)

// recoverHandler wraps a gateway event listener so a panic inside it is
// logged with Poracle's logger and dropped instead of ending the process.
// disgo's event manager also recovers listener panics, but only into its own
// slog output; this keeps the panic, its stack and the event name in the
// Poracle log (and the !pa warnings buffer), and it does not depend on the
// library's choice.
//
// The returned func keeps the concrete event type, which disgo's
// WithEventListenerFunc needs to pick the event it is registered for.
func recoverHandler[E any](event string, fn func(E)) func(E) {
	return func(ev E) {
		defer func() {
			if rv := recover(); rv != nil {
				log.Errorf("discord bot: %s handler panicked: %v\n%s", event, rv, debug.Stack())
			}
		}()
		fn(ev)
	}
}
