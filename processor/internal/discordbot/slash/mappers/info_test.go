package mappers

import (
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestInfoMapperNoSubcommand(t *testing.T) {
	_, err := Info(slashopt.Invocation{})
	if err == nil {
		t.Fatal("expected error for /info with no sub-command")
	}
}

func TestInfoMapperPokemon(t *testing.T) {
	tokens, err := Info(opts{
		subopt("pokemon", sopt("name", "pikachu")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "pikachu" {
		t.Errorf("got %v, want [pikachu]", tokens)
	}
}

func TestInfoMapperPokemonMissingName(t *testing.T) {
	_, err := Info(opts{
		subopt("pokemon"),
	}.inv())
	if err == nil {
		t.Fatal("expected error for /info pokemon with no name")
	}
}

func TestInfoMapperRarity(t *testing.T) {
	tokens, err := Info(opts{
		subopt("rarity"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "rarity" {
		t.Errorf("got %v, want [rarity]", tokens)
	}
}

func TestInfoMapperShiny(t *testing.T) {
	tokens, err := Info(opts{
		subopt("shiny"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "shiny" {
		t.Errorf("got %v, want [shiny]", tokens)
	}
}

func TestInfoMapperWeatherNoCoords(t *testing.T) {
	tokens, err := Info(opts{
		subopt("weather"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "weather" {
		t.Errorf("got %v, want [weather]", tokens)
	}
}

func TestInfoMapperWeatherWithCoords(t *testing.T) {
	tokens, err := Info(opts{
		subopt("weather", sopt("coords", "51.5,-0.1")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 2 || tokens[0] != "weather" || tokens[1] != "51.5,-0.1" {
		t.Errorf("got %v, want [weather 51.5,-0.1]", tokens)
	}
}

func TestLookupInfo(t *testing.T) {
	if Lookup("info") == nil {
		t.Fatal("nil mapper for /info")
	}
}
