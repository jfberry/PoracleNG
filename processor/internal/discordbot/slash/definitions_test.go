package slash

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/disgoorg/disgo/discord"

	"github.com/pokemon/poracleng/processor/internal/i18n"
)

// bundleOpt mutates the per-language message maps used by testBundle.
type bundleOpt func(map[string]map[string]string)

// withOverride lets a test simulate an operator override
// (e.g. config/custom.en.json renaming a slash command).
func withOverride(lang, key, val string) bundleOpt {
	return func(langs map[string]map[string]string) {
		m, ok := langs[lang]
		if !ok {
			m = map[string]string{}
			langs[lang] = m
		}
		m[key] = val
	}
}

// testBundle builds a minimal i18n.Bundle pre-populated with the slash.*
// keys needed by definition tests. Opts can extend or override entries.
func testBundle(t *testing.T, opts ...bundleOpt) *i18n.Bundle {
	t.Helper()

	langs := map[string]map[string]string{
		"en": {
			"slash.cmd.version":    "version",
			"slash.desc.version":   "Show Poracle version",
			"slash.cmd.tracked":    "tracked",
			"slash.desc.tracked":   "List your tracking rules",
			"slash.cmd.help":       "help",
			"slash.desc.help":      "Show help",
			"slash.cmd.info":       "info",
			"slash.desc.info":      "Show your bot registration info",
			"slash.cmd.start":      "start",
			"slash.desc.start":     "Resume alert delivery (after /stop)",
			"slash.cmd.stop":       "stop",
			"slash.desc.stop":      "Pause alert delivery (resume with /start)",
			"slash.cmd.language":   "language",
			"slash.desc.language":  "Show or set your language",
			"slash.cmd.track":      "track",
			"slash.desc.track":     "Track a Pokemon",
			"slash.cmd.raid":       "raid",
			"slash.desc.raid":      "Track a raid boss or raid level",
			"slash.cmd.egg":        "egg",
			"slash.desc.egg":       "Track an egg / raid level",
			"slash.cmd.quest":      "quest",
			"slash.desc.quest":     "Track a quest reward",
			"slash.cmd.invasion":   "invasion",
			"slash.desc.invasion":  "Track a Team Rocket invasion",
			"slash.cmd.incident":   "incident",
			"slash.desc.incident":  "Track a pokestop incident (Kecleon, Gold Pokestop, Showcase…)",
			"slash.cmd.lure":       "lure",
			"slash.desc.lure":      "Track a pokestop lure",
			"slash.cmd.nest":       "nest",
			"slash.desc.nest":      "Track a nesting pokemon",
			"slash.cmd.maxbattle":  "maxbattle",
			"slash.desc.maxbattle": "Track a max (Dynamax) battle",
			"slash.cmd.gym":        "gym",
			"slash.desc.gym":       "Track gym team / slot / battle changes",
			"slash.cmd.fort":       "fort",
			"slash.desc.fort":      "Track pokestop or gym updates",
			"slash.cmd.untrack":    "untrack",
			"slash.desc.untrack":   "Remove a tracking rule",
			"slash.cmd.area":       "area",
			"slash.desc.area":      "Manage your areas",
			"slash.cmd.profile":    "profile",
			"slash.desc.profile":   "Manage your profiles",
			"slash.cmd.location":   "location",
			"slash.desc.location":  "Manage your saved locations",
			"slash.cmd.summary":    "summary",
			"slash.desc.summary":   "Manage scheduled summary digests (e.g. quest)",
		},
	}
	for _, opt := range opts {
		opt(langs)
	}

	b := i18n.NewBundle()
	for lang, msgs := range langs {
		b.AddTranslator(i18n.NewTranslator(lang, msgs))
	}
	b.LinkFallbacks()
	return b
}

func TestVersionDefinition(t *testing.T) {
	bundle := testBundle(t)
	def := buildDefinition(bundle, "cmd.version", "version", nil)
	if def.Name != "version" {
		t.Errorf("name=%q", def.Name)
	}
	if len(def.Options) != 0 {
		t.Errorf("expected 0 options, got %d", len(def.Options))
	}
}

func TestVersionDefinitionRenamedByI18n(t *testing.T) {
	// Operator override (config/custom.en.json) renames /version → /poracle-version
	bundle := testBundle(t, withOverride("en", "slash.cmd.version", "poracle-version"))
	def := buildDefinition(bundle, "cmd.version", "version", nil)
	if def.Name != "poracle-version" {
		t.Errorf("expected renamed, got %q", def.Name)
	}
}

func TestSnapshotVersion(t *testing.T) {
	bundle := testBundle(t)
	def := buildDefinition(bundle, "cmd.version", "version", nil)
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/version.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestAllDefinitionsFiltersByEnable(t *testing.T) {
	bundle := testBundle(t)
	// Read-only commands implemented in buildCommandDef.
	// Empty enable list → return everything we can actually build.
	defs := AllDefinitions(bundle, nil)
	gotNames := map[string]bool{}
	for _, d := range defs {
		gotNames[d.CommandName()] = true
	}
	for _, want := range []string{"version", "tracked", "help", "info", "language"} {
		if !gotNames[want] {
			t.Errorf("expected def for %q, got %v", want, gotNames)
		}
	}

	// Anything outside the keyset in allCommandKeys() (e.g. a typo in
	// operator config) is filtered out.
	defs = AllDefinitions(bundle, []string{"not-a-real-command"})
	if len(defs) != 0 {
		t.Errorf("expected 0 defs when only unimplemented commands enabled, got %d", len(defs))
	}

	// All tracking-mutation commands.
	defs = AllDefinitions(bundle, []string{
		"track", "raid", "egg",
		"quest", "invasion", "lure", "nest", "maxbattle", "gym", "fort",
	})
	if len(defs) != 10 {
		t.Fatalf("expected 10 defs for full tracking-mutation set, got %d", len(defs))
	}

	// /untrack and the user-state commands.
	defs = AllDefinitions(bundle, []string{"untrack", "area", "profile", "location"})
	if len(defs) != 4 {
		t.Fatalf("expected 4 defs for user-state set, got %d", len(defs))
	}

	// Explicit enable that includes "version" → returns just it.
	defs = AllDefinitions(bundle, []string{"version"})
	if len(defs) != 1 || defs[0].CommandName() != "version" {
		t.Errorf("expected version only, got %+v", defs)
	}

	// Explicit enable that includes the read-only user-info commands.
	defs = AllDefinitions(bundle, []string{"tracked", "help", "info", "language"})
	if len(defs) != 4 {
		t.Fatalf("expected 4 defs, got %d", len(defs))
	}
}

func TestSnapshotTracked(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.tracked", "tracked")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.tracked")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/tracked.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotHelp(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.help", "help")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.help")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/help.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotInfo(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.info", "info")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.info")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/info.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotLanguage(t *testing.T) {
	// Pin the bundle's loaded language set so the snapshot is deterministic.
	bundle := testBundle(t,
		withOverride("de", "_seed", ""),
		withOverride("fr", "_seed", ""),
	)
	def := buildCommandDef(bundle, "cmd.language", "language")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.language")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/language.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestLanguageChoicesSorted(t *testing.T) {
	// Bundle gets locales added in non-sorted order; output must still be sorted.
	bundle := testBundle(t,
		withOverride("zh-cn", "_seed", ""),
		withOverride("de", "_seed", ""),
		withOverride("fr", "_seed", ""),
	)
	choices := languageChoices(bundle)
	if len(choices) < 2 {
		t.Fatalf("expected at least 2 choices, got %d", len(choices))
	}
	prev := ""
	for _, c := range choices {
		if prev != "" && c.Value < prev {
			t.Errorf("choices not sorted: %q before %q", prev, c.Value)
		}
		prev = c.Value
	}
}

func TestSnapshotTrack(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.track", "track")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.track")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/track.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotRaid(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.raid", "raid")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.raid")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/raid.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotEgg(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.egg", "egg")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.egg")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/egg.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotQuest(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.quest", "quest")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.quest")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/quest.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotInvasion(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.invasion", "invasion")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.invasion")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/invasion.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotLure(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.lure", "lure")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.lure")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/lure.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotNest(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.nest", "nest")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.nest")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/nest.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotMaxbattle(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.maxbattle", "maxbattle")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.maxbattle")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/maxbattle.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotGym(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.gym", "gym")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.gym")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/gym.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotFort(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.fort", "fort")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.fort")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/fort.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotUntrack(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.untrack", "untrack")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.untrack")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/untrack.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotArea(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.area", "area")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.area")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/area.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotProfile(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.profile", "profile")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.profile")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/profile.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotLocation(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.location", "location")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.location")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/location.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSnapshotSummary(t *testing.T) {
	bundle := testBundle(t)
	def := buildCommandDef(bundle, "cmd.summary", "summary")
	if def == nil {
		t.Fatal("buildCommandDef returned nil for cmd.summary")
	}
	got, err := json.MarshalIndent(def, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want, err := os.ReadFile("testdata/summary.json")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("snapshot drift:\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestCanonShortName(t *testing.T) {
	cases := map[string]string{
		"cmd.version":  "version",
		"cmd.track":    "track",
		"cmd.untrack":  "untrack",
		"cmd.location": "location",
	}
	for in, want := range cases {
		if got := canonShortName(in); got != want {
			t.Errorf("canonShortName(%q)=%q, want %q", in, got, want)
		}
	}
}

// TestGermanLocalizationOnTrackDefinition verifies that when both English
// and German entries are present in the bundle, the /track definition's
// option name, option description, and choice labels all populate their
// German localization maps. This is the operator-facing assertion that
// the three-layer wiring (cmd / opt / choice) made it through to the
// rendered ApplicationCommand.
func TestGermanLocalizationOnTrackDefinition(t *testing.T) {
	bundle := testBundle(t,
		withOverride("en", "slash.opt.track.pokemon", "pokemon"),
		withOverride("en", "slash.opt.track.pokemon.desc", "Pokemon to track"),
		withOverride("en", "slash.opt.track.size", "size"),
		withOverride("en", "slash.opt.track.size.desc", "Pokemon size class"),
		withOverride("en", "slash.choice.track.size.xxl", "XXL"),
		withOverride("de", "slash.cmd.track", "track"),
		withOverride("de", "slash.desc.track", "Ein Pokémon verfolgen"),
		withOverride("de", "slash.opt.track.pokemon", "pokemon"),
		withOverride("de", "slash.opt.track.pokemon.desc", "Pokémon zum Verfolgen"),
		withOverride("de", "slash.opt.track.size", "größe"),
		withOverride("de", "slash.opt.track.size.desc", "Pokémon-Größenklasse"),
		withOverride("de", "slash.choice.track.size.xxl", "XXL"),
	)
	def := buildCommandDef(bundle, "cmd.track", "track")
	if def == nil {
		t.Fatal("nil track def")
	}
	if def.DescriptionLocalizations[discord.LocaleGerman] != "Ein Pokémon verfolgen" {
		t.Errorf("command desc localizations missing German: %v", def.DescriptionLocalizations)
	}

	// Look up the size option and verify localizations propagate through.
	var sizeOpt *discord.ApplicationCommandOptionString
	for _, o := range def.Options {
		if so, ok := o.(discord.ApplicationCommandOptionString); ok && so.Name == "size" {
			sizeOpt = &so
			break
		}
	}
	if sizeOpt == nil {
		t.Fatal("size option not found")
	}
	if sizeOpt.NameLocalizations[discord.LocaleGerman] != "größe" {
		t.Errorf("size NameLocalizations[de] = %q, want \"größe\"", sizeOpt.NameLocalizations[discord.LocaleGerman])
	}
	if sizeOpt.DescriptionLocalizations[discord.LocaleGerman] != "Pokémon-Größenklasse" {
		t.Errorf("size DescriptionLocalizations[de] = %q, want \"Pokémon-Größenklasse\"", sizeOpt.DescriptionLocalizations[discord.LocaleGerman])
	}

	// Verify the xxl choice within size shows German localization. Choice
	// value stays canonical English regardless of i18n.
	var xxlChoice *discord.ApplicationCommandOptionChoiceString
	for i := range sizeOpt.Choices {
		if sizeOpt.Choices[i].Value == "xxl" {
			xxlChoice = &sizeOpt.Choices[i]
			break
		}
	}
	if xxlChoice == nil {
		t.Fatal("xxl choice not found")
	}
	if xxlChoice.NameLocalizations[discord.LocaleGerman] != "XXL" {
		t.Errorf("xxl choice NameLocalizations[de] = %q", xxlChoice.NameLocalizations[discord.LocaleGerman])
	}
	// Critical: choice value must remain canonical English so the mapper
	// resolves correctly regardless of the user's client locale.
	if xxlChoice.Value != "xxl" {
		t.Errorf("xxl choice value drifted: %v", xxlChoice.Value)
	}
}

// optionLocalizations returns an option's name, name/description
// localizations and per-choice name localizations, whatever its concrete
// disgo type.
func optionLocalizations(o discord.ApplicationCommandOption) (name string, nameLoc, descLoc map[discord.Locale]string, choiceLocs map[string]map[discord.Locale]string) {
	choiceLocs = map[string]map[discord.Locale]string{}
	switch v := o.(type) {
	case discord.ApplicationCommandOptionString:
		for _, c := range v.Choices {
			choiceLocs[c.Name] = c.NameLocalizations
		}
		return v.Name, v.NameLocalizations, v.DescriptionLocalizations, choiceLocs
	case discord.ApplicationCommandOptionInt:
		for _, c := range v.Choices {
			choiceLocs[c.Name] = c.NameLocalizations
		}
		return v.Name, v.NameLocalizations, v.DescriptionLocalizations, choiceLocs
	case discord.ApplicationCommandOptionBool:
		return v.Name, v.NameLocalizations, v.DescriptionLocalizations, choiceLocs
	case discord.ApplicationCommandOptionSubCommand:
		return v.Name, v.NameLocalizations, v.DescriptionLocalizations, choiceLocs
	case discord.ApplicationCommandOptionSubCommandGroup:
		return v.Name, v.NameLocalizations, v.DescriptionLocalizations, choiceLocs
	}
	return o.OptionName(), nil, nil, choiceLocs
}

// TestEnglishOnlyBundleEmitsNoLocalizations confirms the test-bundle baseline:
// when only English is loaded, every level (cmd / opt / choice) emits no
// localization maps. This is what keeps snapshot fixtures stable as the
// German bundle grows.
func TestEnglishOnlyBundleEmitsNoLocalizations(t *testing.T) {
	bundle := testBundle(t,
		withOverride("en", "slash.opt.track.pokemon", "pokemon"),
		withOverride("en", "slash.opt.track.pokemon.desc", "Pokemon to track"),
	)
	def := buildCommandDef(bundle, "cmd.track", "track")
	if def == nil {
		t.Fatal("nil track def")
	}
	if def.NameLocalizations != nil {
		t.Errorf("command NameLocalizations expected nil, got %v", def.NameLocalizations)
	}
	if def.DescriptionLocalizations != nil {
		t.Errorf("command DescriptionLocalizations expected nil, got %v", def.DescriptionLocalizations)
	}
	for _, o := range def.Options {
		name, nameLoc, descLoc, choiceLocs := optionLocalizations(o)
		if nameLoc != nil {
			t.Errorf("option %q NameLocalizations expected nil, got %v", name, nameLoc)
		}
		if descLoc != nil {
			t.Errorf("option %q DescriptionLocalizations expected nil, got %v", name, descLoc)
		}
		for cname, loc := range choiceLocs {
			if loc != nil {
				t.Errorf("choice %q NameLocalizations expected nil, got %v", cname, loc)
			}
		}
	}
}

// TestEditOptionOnlyOnEditCapableCommands pins the `edit` option to the
// tracking commands whose text form honours it (track, raid, egg, lure).
func TestEditOptionOnlyOnEditCapableCommands(t *testing.T) {
	bundle := testBundle(t)
	want := map[string]bool{"track": true, "raid": true, "egg": true, "lure": true}
	for _, canon := range []string{"track", "raid", "egg", "lure", "quest", "invasion", "incident", "nest", "maxbattle", "gym", "fort"} {
		def := buildCommandDef(bundle, "cmd."+canon, canon)
		if def == nil {
			t.Fatalf("nil def for %s", canon)
		}
		has := false
		for _, o := range def.Options {
			if o.OptionName() == "edit" {
				has = true
			}
		}
		if has != want[canon] {
			t.Errorf("/%s has edit option = %v, want %v", canon, has, want[canon])
		}
	}
}
