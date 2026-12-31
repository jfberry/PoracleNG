package telegrambot

import (
	"strings"
	"unicode"
)

// stripBotMentions handles Telegram's "/command@botusername" form. In groups
// with several bots Telegram appends the bot's username to commands picked
// from the command menu, and users can type it to address one bot.
//
// Each line is a separate command (see bot.Parser.Parse), so each line is
// checked on its own: a leading "/command@<username>" addressed to this bot
// (case-insensitive) becomes "/command"; a line whose command is addressed to
// another bot is dropped; every other line is kept unchanged. When username
// is unknown (getMe failed at startup) no mention can be confirmed as ours,
// so every suffixed command is dropped.
func stripBotMentions(text, username string) string {
	if !strings.Contains(text, "@") {
		return text
	}
	lines := strings.Split(text, "\n")
	kept := lines[:0]
	for _, line := range lines {
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		if !strings.HasPrefix(trimmed, "/") {
			kept = append(kept, line)
			continue
		}
		end := strings.IndexFunc(trimmed, unicode.IsSpace)
		if end < 0 {
			end = len(trimmed)
		}
		command, rest := trimmed[:end], trimmed[end:]
		at := strings.IndexByte(command, '@')
		if at < 0 {
			kept = append(kept, line)
			continue
		}
		if username == "" || !strings.EqualFold(command[at+1:], username) {
			continue // addressed to another bot
		}
		kept = append(kept, command[:at]+rest)
	}
	return strings.Join(kept, "\n")
}
