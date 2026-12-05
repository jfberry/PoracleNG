package telegrambot

import "testing"

func TestStripBotMentions(t *testing.T) {
	tests := []struct {
		name, text, username, want string
	}{
		{"plain command unchanged", "/poracle", "PoracleBot", "/poracle"},
		{"own mention stripped", "/poracle@PoracleBot", "PoracleBot", "/poracle"},
		{"own mention case-insensitive", "/poracle@poraclebot", "PoracleBot", "/poracle"},
		{"own mention with args", "/track@PoracleBot pikachu iv100", "PoracleBot", "/track pikachu iv100"},
		{"other bot ignored", "/poracle@OtherBot", "PoracleBot", ""},
		{"other bot with args ignored", "/track@OtherBot pikachu", "PoracleBot", ""},
		{"username prefix is not a match", "/poracle@PoracleBotX", "PoracleBot", ""},
		{"unknown username drops suffixed", "/poracle@PoracleBot", "", ""},
		{"unknown username keeps plain", "/poracle", "", "/poracle"},
		{"at sign in args untouched", "/location me@home", "PoracleBot", "/location me@home"},
		{"non-command text untouched", "hello @PoracleBot", "PoracleBot", "hello @PoracleBot"},
		{
			"multi-line mixed",
			"/track@PoracleBot pikachu\n/raid@OtherBot level5\n/egg level5",
			"PoracleBot",
			"/track pikachu\n/egg level5",
		},
		{"leading whitespace", "  /help@PoracleBot", "PoracleBot", "/help"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stripBotMentions(tt.text, tt.username); got != tt.want {
				t.Errorf("stripBotMentions(%q, %q) = %q, want %q", tt.text, tt.username, got, tt.want)
			}
		})
	}
}
