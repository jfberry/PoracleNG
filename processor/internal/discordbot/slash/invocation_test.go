package slash

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// slashData decodes an application-command interaction payload the way the
// gateway does and returns its slash data.
func slashData(t *testing.T, data string) discord.SlashCommandInteractionData {
	t.Helper()
	var i discord.ApplicationCommandInteraction
	payload := `{"id":"1","application_id":"2","type":2,"token":"tok","channel":{"id":"3","type":0},"channel_id":"3","user":{"id":"4","username":"u"},"locale":"en-US","data":` + data + `}`
	if err := json.Unmarshal([]byte(payload), &i); err != nil {
		t.Fatalf("decode interaction: %v", err)
	}
	d, ok := i.Data.(discord.SlashCommandInteractionData)
	if !ok {
		t.Fatalf("data is %T, want slash data", i.Data)
	}
	return d
}

// autocompleteData decodes autocomplete interaction data.
func autocompleteData(t *testing.T, data string) discord.AutocompleteInteractionData {
	t.Helper()
	var i discord.AutocompleteInteraction
	payload := `{"id":"1","application_id":"2","type":4,"token":"tok","channel":{"id":"3","type":0},"channel_id":"3","user":{"id":"4","username":"u"},"locale":"en-US","data":` + data + `}`
	if err := json.Unmarshal([]byte(payload), &i); err != nil {
		t.Fatalf("decode interaction: %v", err)
	}
	return i.Data
}

// TestInvocationFromDisgo_MatchesDiscordgoCases runs the five cases the
// discordgo converter was pinned by (flat, sub, group with a bare sub, a
// focused non-string option, a focused option inside a sub-command) through
// the disgo converter, from the JSON Discord sends, and checks the
// Invocation is identical to what the discordgo converter produced.
func TestInvocationFromDisgo_MatchesDiscordgoCases(t *testing.T) {
	cases := []struct {
		name string
		got  func(t *testing.T) slashopt.Invocation
		want slashopt.Invocation
	}{
		{
			name: "Flat",
			got: func(t *testing.T) slashopt.Invocation {
				return invocationFromDisgo(slashData(t, `{"id":"9","name":"track","type":1,"options":[
					{"name":"pokemon","type":3,"value":"pikachu"},
					{"name":"iv","type":4,"value":90},
					{"name":"shiny","type":5,"value":true}]}`))
			},
			want: slashopt.Invocation{Command: "track", Options: map[string]slashopt.Value{
				"pokemon": {Type: slashopt.OptionString, Str: "pikachu"},
				"iv":      {Type: slashopt.OptionInteger, Num: 90},
				"shiny":   {Type: slashopt.OptionBoolean, Bool: true},
			}},
		},
		{
			name: "Sub",
			got: func(t *testing.T) slashopt.Invocation {
				return invocationFromDisgo(slashData(t, `{"id":"9","name":"area","type":1,"options":[
					{"name":"add","type":1,"options":[{"name":"area","type":3,"value":"a,b"}]}]}`))
			},
			want: slashopt.Invocation{Command: "area", Sub: "add", Options: map[string]slashopt.Value{
				"area": {Type: slashopt.OptionString, Str: "a,b"},
			}},
		},
		{
			name: "GroupBareSub",
			got: func(t *testing.T) slashopt.Invocation {
				return invocationFromDisgo(slashData(t, `{"id":"9","name":"summary","type":1,"options":[
					{"name":"quest","type":2,"options":[{"name":"now","type":1}]}]}`))
			},
			want: slashopt.Invocation{Command: "summary", Group: "quest", Sub: "now", Options: map[string]slashopt.Value{}},
		},
		{
			name: "FocusedNonStringKeepsText",
			got: func(t *testing.T) slashopt.Invocation {
				return invocationFromDisgoAutocomplete(autocompleteData(t, `{"id":"9","name":"track","type":1,"options":[
					{"name":"distance","type":4,"value":"12","focused":true}]}`))
			},
			want: slashopt.Invocation{Command: "track", Focused: "distance", Options: map[string]slashopt.Value{
				"distance": {Type: slashopt.OptionInteger, Str: "12"},
			}},
		},
		{
			name: "FocusedInSub",
			got: func(t *testing.T) slashopt.Invocation {
				return invocationFromDisgoAutocomplete(autocompleteData(t, `{"id":"9","name":"untrack","type":1,"options":[
					{"name":"raid","type":1,"options":[{"name":"tracking","type":3,"value":"12","focused":true}]}]}`))
			},
			want: slashopt.Invocation{Command: "untrack", Sub: "raid", Focused: "tracking", Options: map[string]slashopt.Value{
				"tracking": {Type: slashopt.OptionString, Str: "12"},
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(t); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got  %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

// A focused numeric option Discord sends as a JSON number keeps its text too.
func TestInvocationFromDisgo_FocusedNumberKeepsText(t *testing.T) {
	inv := invocationFromDisgoAutocomplete(autocompleteData(t, `{"id":"9","name":"track","type":1,"options":[
		{"name":"distance","type":4,"value":12,"focused":true}]}`))
	if v := inv.Options["distance"]; inv.Focused != "distance" || v.Str != "12" || v.Num != 12 {
		t.Errorf("got %+v", inv)
	}
}

func TestFormatInvocation_Deterministic(t *testing.T) {
	inv := slashopt.Invocation{
		Command: "track",
		Options: map[string]slashopt.Value{
			"b": {Type: slashopt.OptionInteger, Num: 2},
			"a": {Type: slashopt.OptionString, Str: "x"},
		},
	}
	for i := 0; i < 20; i++ {
		if got := formatInvocation(inv); got != "/track a:x b:2" {
			t.Fatalf("got %q", got)
		}
	}
}
