package autocomplete

import (
	"context"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/config"
	"github.com/pokemon/poracleng/processor/internal/gamedata"
	"github.com/pokemon/poracleng/processor/internal/i18n"
)

// pokemonTestDeps builds a minimal *bot.BotDeps for the pokemon-name
// autocomplete tests. The Monsters map holds species 1 (Bulbasaur), 6
// (Charizard), and 25 (Pikachu); English names come from a hand-built
// Translator. A German translator is added so we can verify userLang
// localisation without depending on shipped locale files.
func pokemonTestDeps(t *testing.T) *bot.BotDeps {
	t.Helper()
	bundle := i18n.NewBundle()
	bundle.AddTranslator(i18n.NewTranslator("en", map[string]string{
		"poke_1":  "Bulbasaur",
		"poke_6":  "Charizard",
		"poke_25": "Pikachu",
	}))
	bundle.AddTranslator(i18n.NewTranslator("de", map[string]string{
		"poke_25": "Pikachu",
		"poke_6":  "Glurak",
	}))
	bundle.LinkFallbacks()

	gd := &gamedata.GameData{
		Monsters: map[gamedata.MonsterKey]*gamedata.Monster{
			{ID: 1, Form: 0}:  {PokemonID: 1},
			{ID: 6, Form: 0}:  {PokemonID: 6},
			{ID: 25, Form: 0}: {PokemonID: 25},
		},
	}
	return &bot.BotDeps{Translations: bundle, GameData: gd, Cfg: &config.Config{}}
}

func TestPokemon_ExactMatchFirst(t *testing.T) {
	deps := pokemonTestDeps(t)
	out := Pokemon(context.Background(), deps, "pikachu", "en")
	if len(out) == 0 {
		t.Fatalf("expected at least 1 choice")
	}
	if out[0].Label != "Pikachu" {
		t.Errorf("first choice = %q, want Pikachu", out[0].Label)
	}
	if out[0].Value != "pikachu" {
		t.Errorf("Value = %q, want canonical lowercase 'pikachu'", out[0].Value)
	}
}

func TestPokemon_PrefixMatch(t *testing.T) {
	deps := pokemonTestDeps(t)
	out := Pokemon(context.Background(), deps, "char", "en")
	found := false
	for _, c := range out {
		if c.Label == "Charizard" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("Charizard missing from prefix 'char' results: %+v", out)
	}
}

func TestPokemon_EmptyFocusedReturnsAlphabeticalTop(t *testing.T) {
	// When the user has clicked the field but typed nothing, return entries
	// sorted alphabetically by label so Discord shows a non-empty dropdown.
	// Capped at 25 by the function itself. "Everything" is prepended as a
	// head entry when EverythingFlagPermissions is not "deny"; the rest
	// remain alphabetical.
	deps := pokemonTestDeps(t)
	out := Pokemon(context.Background(), deps, "", "en")
	if len(out) == 0 {
		t.Fatal("empty focused: expected non-empty results, got 0 entries")
	}
	if len(out) > 25 {
		t.Errorf("expected ≤25 entries, got %d", len(out))
	}
	start := 0
	if out[0].Label == "Everything" {
		start = 1 // head, not part of the alphabetical body
	}
	for i := start + 1; i < len(out); i++ {
		if out[i-1].Label > out[i].Label {
			t.Errorf("results not alphabetical at index %d: %q > %q", i, out[i-1].Label, out[i].Label)
		}
	}
}

func TestPokemon_EverythingSuppressedByDenyPolicy(t *testing.T) {
	deps := pokemonTestDeps(t)
	deps.Cfg.Tracking.EverythingFlagPermissions = "deny"
	out := Pokemon(context.Background(), deps, "", "en")
	for _, c := range out {
		if c.Label == "Everything" {
			t.Errorf("'Everything' entry leaked through deny policy")
		}
	}
}

func TestPokemon_EverythingPrefixMatch(t *testing.T) {
	// Typing "ever" should keep Everything in the list (prefix match).
	deps := pokemonTestDeps(t)
	out := Pokemon(context.Background(), deps, "ever", "en")
	found := false
	for _, c := range out {
		if c.Label == "Everything" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected 'Everything' to appear for prefix 'ever', got %+v", out)
	}
}

func TestPokemon_ValueIsCanonicalEnglishLowercase(t *testing.T) {
	// User typing in German still gets the canonical English lowercase
	// in Value so the dispatcher can resolve the same id-string later.
	deps := pokemonTestDeps(t)
	out := Pokemon(context.Background(), deps, "glurak", "de")
	if len(out) == 0 {
		t.Fatalf("expected match for 'glurak'")
	}
	if out[0].Label != "Glurak" {
		t.Errorf("Name = %q, want localized 'Glurak'", out[0].Label)
	}
	if out[0].Value != "charizard" {
		t.Errorf("Value = %q, want canonical 'charizard'", out[0].Value)
	}
}

func TestPokemon_NumericIDMatch(t *testing.T) {
	deps := pokemonTestDeps(t)
	out := Pokemon(context.Background(), deps, "25", "en")
	found := false
	for _, c := range out {
		if c.Value == "pikachu" {
			found = true
		}
	}
	if !found {
		t.Errorf("numeric ID '25' didn't surface Pikachu: %+v", out)
	}
}
