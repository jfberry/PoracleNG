package slash

import (
	"testing"

	"github.com/bwmarrin/discordgo"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

type dgOpt = discordgo.ApplicationCommandInteractionDataOption

func TestFromDiscordgo_Flat(t *testing.T) {
	inv := invocationFromDiscordgo(discordgo.ApplicationCommandInteractionData{
		Name: "track",
		Options: []*dgOpt{
			{Name: "pokemon", Type: discordgo.ApplicationCommandOptionString, Value: "pikachu"},
			{Name: "iv", Type: discordgo.ApplicationCommandOptionInteger, Value: float64(90)},
			{Name: "shiny", Type: discordgo.ApplicationCommandOptionBoolean, Value: true},
		},
	})
	if inv.Command != "track" || inv.Sub != "" || inv.Group != "" {
		t.Fatalf("bad shape: %+v", inv)
	}
	if inv.Options["iv"].Int() != 90 {
		t.Errorf("iv = %d", inv.Options["iv"].Int())
	}
	if !inv.Options["shiny"].Bool {
		t.Error("shiny not true")
	}
	if inv.String("pokemon") != "pikachu" {
		t.Errorf("pokemon = %q", inv.String("pokemon"))
	}
}

func TestFromDiscordgo_Sub(t *testing.T) {
	inv := invocationFromDiscordgo(discordgo.ApplicationCommandInteractionData{
		Name: "area",
		Options: []*dgOpt{{
			Name: "add", Type: discordgo.ApplicationCommandOptionSubCommand,
			Options: []*dgOpt{{Name: "area", Type: discordgo.ApplicationCommandOptionString, Value: "a,b"}},
		}},
	})
	if inv.Sub != "add" || inv.String("area") != "a,b" {
		t.Errorf("got %+v", inv)
	}
}

func TestFromDiscordgo_GroupBareSub(t *testing.T) {
	inv := invocationFromDiscordgo(discordgo.ApplicationCommandInteractionData{
		Name: "summary",
		Options: []*dgOpt{{
			Name: "quest", Type: discordgo.ApplicationCommandOptionSubCommandGroup,
			Options: []*dgOpt{{Name: "now", Type: discordgo.ApplicationCommandOptionSubCommand}},
		}},
	})
	if inv.Group != "quest" || inv.Sub != "now" || len(inv.Options) != 0 {
		t.Errorf("got %+v", inv)
	}
}

func TestFromDiscordgo_FocusedNonStringKeepsText(t *testing.T) {
	inv := invocationFromDiscordgo(discordgo.ApplicationCommandInteractionData{
		Name: "track",
		Options: []*dgOpt{
			{Name: "distance", Type: discordgo.ApplicationCommandOptionInteger, Value: "12", Focused: true},
		},
	})
	if inv.Focused != "distance" || inv.Options["distance"].Str != "12" {
		t.Errorf("got %+v", inv)
	}
}

func TestFromDiscordgo_FocusedInSub(t *testing.T) {
	inv := invocationFromDiscordgo(discordgo.ApplicationCommandInteractionData{
		Name: "untrack",
		Options: []*dgOpt{{
			Name: "raid",
			Type: discordgo.ApplicationCommandOptionSubCommand,
			Options: []*dgOpt{
				{Name: "tracking", Type: discordgo.ApplicationCommandOptionString, Focused: true, Value: "12"},
			},
		}},
	})
	if inv.Sub != "raid" || inv.Focused != "tracking" || inv.Options["tracking"].Str != "12" {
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
