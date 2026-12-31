package slash

import (
	"reflect"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/mappers"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// renamedNames builds the name map for a bundle that renames the raid boss
// option, the /area add sub-command, the /summary quest group, a sub-command
// inside it, and the /raid command itself (#376).
func renamedNames(t *testing.T) slashNames {
	t.Helper()
	return buildSlashNames(testBundle(t,
		withOverride("en", "slash.cmd.raid", "boss-raid"),
		withOverride("en", "slash.opt.raid.boss", "pokemon"),
		withOverride("en", "slash.opt.area.add", "include"),
		withOverride("en", "slash.opt.area.add.area", "name"),
		withOverride("en", "slash.opt.summary.quest", "quests"),
		withOverride("en", "slash.opt.summary.quest.settime", "schedule"),
	))
}

func TestCanonicalize_RenamedOptionReachesRaidMapper(t *testing.T) {
	names := renamedNames(t)
	inv := names.canonicalize(invocationFromDisgo(slashData(t, `{"id":"9","name":"boss-raid","type":1,"options":[
		{"name":"pokemon","type":3,"value":"mewtwo"}]}`)))

	if inv.Command != "raid" {
		t.Fatalf("Command = %q, want raid", inv.Command)
	}
	if _, ok := inv.Options["boss"]; !ok {
		t.Fatalf("Options = %v, want a boss key", inv.Options)
	}
	tokens, err := mappers.Lookup(inv.Command)(inv)
	if err != nil {
		t.Fatalf("raid mapper: %v", err)
	}
	if len(tokens) == 0 || tokens[0] != "mewtwo" {
		t.Errorf("tokens = %v, want mewtwo first", tokens)
	}
}

func TestCanonicalize_RenamedSubCommandReachesAreaBranch(t *testing.T) {
	names := renamedNames(t)
	inv := names.canonicalize(invocationFromDisgo(slashData(t, `{"id":"9","name":"area","type":1,"options":[
		{"name":"include","type":1,"options":[{"name":"name","type":3,"value":"downtown"}]}]}`)))

	tokens, err := mappers.Lookup(inv.Command)(inv)
	if err != nil {
		t.Fatalf("area mapper: %v", err)
	}
	if want := []string{"add", "downtown"}; !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens = %v, want %v", tokens, want)
	}
}

func TestCanonicalize_RenamedGroupAndSub(t *testing.T) {
	names := renamedNames(t)
	inv := names.canonicalize(invocationFromDisgo(slashData(t, `{"id":"9","name":"summary","type":1,"options":[
		{"name":"quests","type":2,"options":[{"name":"schedule","type":1,"options":[
			{"name":"times","type":3,"value":"mon07:30"}]}]}]}`)))

	if inv.Group != "quest" || inv.Sub != "settime" {
		t.Fatalf("Group/Sub = %q/%q, want quest/settime", inv.Group, inv.Sub)
	}
	if inv.String("times") != "mon07:30" {
		t.Errorf("times = %q", inv.String("times"))
	}
}

func TestCanonicalize_FocusedResolvesToBuiltinName(t *testing.T) {
	names := renamedNames(t)
	inv := names.canonicalize(invocationFromDisgoAutocomplete(autocompleteData(t, `{"id":"9","name":"boss-raid","type":1,"options":[
		{"name":"pokemon","type":3,"value":"mew","focused":true}]}`)))

	if inv.Command != "raid" || inv.Focused != "boss" {
		t.Fatalf("Command/Focused = %q/%q, want raid/boss", inv.Command, inv.Focused)
	}
	if inv.Options["boss"].Str != "mew" {
		t.Errorf("boss = %q, want mew", inv.Options["boss"].Str)
	}
}

// A name registered under one parent must not be translated under another:
// "pokemon" is the renamed boss on /raid but a real option on /track.
func TestCanonicalize_RenamesAreScopedToTheirParent(t *testing.T) {
	names := renamedNames(t)
	inv := names.canonicalize(slashopt.Invocation{Command: "track", Options: map[string]slashopt.Value{
		"pokemon": {Type: slashopt.OptionString, Str: "pikachu"},
	}})
	if _, ok := inv.Options["pokemon"]; !ok {
		t.Errorf("Options = %v, want pokemon kept on /track", inv.Options)
	}
}

func TestCanonicalize_NoOverridesIsIdentity(t *testing.T) {
	names := buildSlashNames(testBundle(t))
	in := slashopt.Invocation{Command: "summary", Group: "quest", Sub: "settime", Focused: "times", Options: map[string]slashopt.Value{
		"times": {Type: slashopt.OptionString, Str: "mon"},
	}}
	if got := names.canonicalize(in); !reflect.DeepEqual(got, in) {
		t.Errorf("canonicalize = %+v, want %+v", got, in)
	}
}

// Names the map does not know (a stale registration from before a rename)
// pass through unchanged.
func TestCanonicalize_UnknownNamesPassThrough(t *testing.T) {
	names := renamedNames(t)
	in := slashopt.Invocation{Command: "raid", Options: map[string]slashopt.Value{
		"boss": {Type: slashopt.OptionString, Str: "mewtwo"},
	}}
	if got := names.canonicalize(in); !reflect.DeepEqual(got, in) {
		t.Errorf("canonicalize = %+v, want %+v", got, in)
	}
	in = slashopt.Invocation{Command: "nope", Sub: "x", Options: map[string]slashopt.Value{"y": {}}}
	if got := names.canonicalize(in); !reflect.DeepEqual(got, in) {
		t.Errorf("canonicalize = %+v, want %+v", got, in)
	}
}

func TestAttachBuildsSlashNames(t *testing.T) {
	d := NewDispatcher(Config{})
	d.Attach(nil, nil, nil, nil, testBundle(t, withOverride("en", "slash.opt.raid.boss", "pokemon")), nil)
	if got := d.names["raid"].child("pokemon").canonical("pokemon"); got != "boss" {
		t.Errorf("raid pokemon → %q, want boss", got)
	}
}
