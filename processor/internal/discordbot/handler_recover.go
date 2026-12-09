package discordbot

import (
	"runtime/debug"

	"github.com/bwmarrin/discordgo"
	log "github.com/sirupsen/logrus"
)

// recoverHandler wraps a discordgo event handler so a panic inside it is
// logged and dropped instead of ending the process. discordgo starts each
// handler in its own goroutine with no recover, so one malformed event (or
// a bug in our handler) would otherwise take down alert delivery too.
//
// The returned func keeps the concrete handler type, which discordgo's
// AddHandler needs to pick the event it is registered for.
func recoverHandler[T any](event string, fn func(*discordgo.Session, T)) func(*discordgo.Session, T) {
	return func(s *discordgo.Session, ev T) {
		defer func() {
			if rv := recover(); rv != nil {
				log.Errorf("discord bot: %s handler panicked: %v\n%s", event, rv, debug.Stack())
			}
		}()
		fn(s, ev)
	}
}
