package slash

import (
	"encoding/json"
	"testing"

	"github.com/disgoorg/disgo/discord"
)

// registeredCommands decodes a Discord GET-commands response body, the same
// way disgo's REST client does, so tests see real discord.SlashCommand values
// (whose id and name are unexported).
func registeredCommands(t *testing.T, body string) []discord.ApplicationCommand {
	t.Helper()
	var raw []discord.UnmarshalApplicationCommand
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("decode commands: %v", err)
	}
	out := make([]discord.ApplicationCommand, len(raw))
	for i, c := range raw {
		out[i] = c.ApplicationCommand
	}
	return out
}

// Discord addresses a subcommand by its full path but always with the
// TOP-LEVEL command's id, and a command that only holds subcommands is not
// itself invocable. FlattenCommands has to encode both rules.
func TestFlattenCommands(t *testing.T) {
	// Plain options (not subcommands, like track's pokemon) must NOT split
	// the command.
	cmds := registeredCommands(t, `[
		{"id":"111","type":1,"name":"help","description":"h"},
		{"id":"222","type":1,"name":"untrack","description":"u","options":[
			{"type":1,"name":"raid","description":"r"},
			{"type":1,"name":"pokemon","description":"p"}
		]},
		{"id":"333","type":1,"name":"summary","description":"s","options":[
			{"type":2,"name":"quest","description":"q","options":[
				{"type":1,"name":"settime","description":"st"},
				{"type":1,"name":"now","description":"n"}
			]}
		]},
		{"id":"444","type":1,"name":"track","description":"t","options":[
			{"type":3,"name":"pokemon","description":"p"}
		]}
	]`)

	got := FlattenCommands(cmds)

	want := []CommandMention{
		{Path: "help", ID: "111"},
		{Path: "summary quest now", ID: "333"},
		{Path: "summary quest settime", ID: "333"},
		{Path: "track", ID: "444"},
		{Path: "untrack pokemon", ID: "222"},
		{Path: "untrack raid", ID: "222"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d mentions, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A parent that holds subcommands is not invocable on its own, so it must not
// appear as a bare path alongside its children.
func TestFlattenCommandsOmitsNonInvocableParent(t *testing.T) {
	got := FlattenCommands(registeredCommands(t, `[
		{"id":"222","type":1,"name":"untrack","description":"u","options":[
			{"type":1,"name":"raid","description":"r"}
		]}
	]`))
	for _, m := range got {
		if m.Path == "untrack" {
			t.Fatalf("bare parent %q must not be listed: %+v", m.Path, got)
		}
	}
}

func TestFlattenCommandsEmpty(t *testing.T) {
	if got := FlattenCommands(nil); len(got) != 0 {
		t.Fatalf("expected no mentions, got %+v", got)
	}
}

// Mention renders Discord's clickable command syntax.
func TestCommandMentionMention(t *testing.T) {
	m := CommandMention{Path: "untrack raid", ID: "222"}
	if got := m.Mention(); got != "</untrack raid:222>" {
		t.Errorf("Mention() = %q, want %q", got, "</untrack raid:222>")
	}
}

// ListRegistered reads live from Discord, because SyncCommands discards the
// ids and its fingerprint cache usually skips the push entirely.
func TestListRegisteredFetchesFromDiscord(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true, Global: true})
	d.appID = "123"
	d.commandsAPI = &fakeSession{registered: map[string][]discord.ApplicationCommand{
		"":    registeredCommands(t, `[{"id":"111","type":1,"name":"help","description":"h"}]`),
		"555": registeredCommands(t, `[{"id":"666","type":1,"name":"track","description":"t"}]`),
	}}

	got, err := d.ListRegistered("")
	if err != nil {
		t.Fatalf("ListRegistered: %v", err)
	}
	if len(got) != 1 || got[0].Mention() != "</help:111>" {
		t.Fatalf("got %+v, want one </help:111>", got)
	}

	got, err = d.ListRegistered("555")
	if err != nil {
		t.Fatalf("ListRegistered guild: %v", err)
	}
	if len(got) != 1 || got[0].Mention() != "</track:666>" {
		t.Fatalf("got %+v, want one </track:666>", got)
	}

	if _, err := d.ListRegistered("not-a-guild"); err == nil {
		t.Fatal("expected an error for an unparseable guild id")
	}
}

func TestListRegisteredNotConfigured(t *testing.T) {
	d := NewDispatcher(Config{Enabled: true})
	if _, err := d.ListRegistered(""); err == nil {
		t.Fatal("expected an error when appID is unset")
	}
	d.appID = "app123" // not a snowflake
	d.commandsAPI = &fakeSession{}
	if _, err := d.ListRegistered(""); err == nil {
		t.Fatal("expected an error when appID does not parse")
	}
}
