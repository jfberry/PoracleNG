package slash

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/i18n"
)

// The wire fixtures pin the exact JSON payload the slash definitions send to
// Discord's bulk-overwrite endpoint. They were first captured from the
// discordgo definitions, before the port to disgo types, so the comparison
// test proves the port changed no name, description, option, choice,
// required/autocomplete flag or localization.
//
// Global and per-guild registration send the same payload (SyncCommands pushes
// one AllDefinitions result to every scope), so one capture per bundle/enable
// variant covers both scopes.
//
// Regenerate with UPDATE_DEFINITIONS_WIRE=1 (writes both files below).
const (
	wireFixturePath       = "testdata/definitions_wire.json"
	wireBundleFixturePath = "testdata/definitions_wire_bundle.json"
)

// wireSyntheticLocales seeds slash.* entries for every Poracle locale that
// maps to a Discord locale, so the capture exercises the full locale map
// (not just the German strings the embedded bundle ships). Each entry also
// carries an invalid slash name ("bad name" has a space) to pin that invalid
// name localizations are dropped while descriptions with spaces are kept.
var wireSyntheticLocales = map[string]string{
	"fr":    "suivre",
	"es":    "rastrear",
	"it":    "traccia",
	"nl":    "volgen",
	"pl":    "sledz",
	"ru":    "отслеживать",
	"ja":    "追跡",
	"zh-cn": "追踪",
	"zh-tw": "追蹤",
	"ko":    "추적",
	"sv":    "spara",
	"pt-br": "rastrear",
	"nb-no": "spor", // no Discord mapping: must emit nothing
}

// buildWireBundleMessages returns the hermetic message set the wire variants
// use: every slash.* key of every embedded locale, plus the synthetic
// per-locale entries above. Stored as a fixture so later Crowdin updates to
// the embedded locale files don't break the comparison.
func buildWireBundleMessages() map[string]map[string]string {
	embedded := i18n.Load("")
	out := map[string]map[string]string{}
	for _, lang := range embedded.LoadedLanguages() {
		msgs := map[string]string{}
		if tr := embedded.For(lang); tr != nil {
			for k, v := range tr.Messages() {
				if strings.HasPrefix(k, "slash.") {
					msgs[k] = v
				}
			}
		}
		out[lang] = msgs
	}
	for lang, name := range wireSyntheticLocales {
		m, ok := out[lang]
		if !ok {
			m = map[string]string{}
			out[lang] = m
		}
		m["slash.cmd.track"] = name
		m["slash.desc.track"] = "desc " + lang + " track"
		m["slash.opt.track.pokemon"] = name + "_pokemon"
		m["slash.opt.track.pokemon.desc"] = "desc " + lang + " pokemon option"
		m["slash.opt.raid.level"] = "bad name"
		m["slash.opt.raid.level.desc"] = "desc " + lang + " level option"
		m["slash.choice.track.size.xxl"] = "XXL " + lang
		m["slash.choice.raid.team.2"] = "Valor " + lang
		m["slash.choice.raid.level.mega"] = "Mega " + lang
	}
	return out
}

func bundleFromMessages(langs map[string]map[string]string) *i18n.Bundle {
	b := i18n.NewBundle()
	for lang, msgs := range langs {
		b.AddTranslator(i18n.NewTranslator(lang, msgs))
	}
	b.LinkFallbacks()
	return b
}

func loadWireBundle(t *testing.T) *i18n.Bundle {
	t.Helper()
	data, err := os.ReadFile(wireBundleFixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", wireBundleFixturePath, err)
	}
	var langs map[string]map[string]string
	if err := json.Unmarshal(data, &langs); err != nil {
		t.Fatalf("parse %s: %v", wireBundleFixturePath, err)
	}
	return bundleFromMessages(langs)
}

type wireVariant struct {
	name   string
	bundle func(t *testing.T) *i18n.Bundle
	enable []string
}

func wireVariants() []wireVariant {
	return []wireVariant{
		{name: "embedded_all", bundle: loadWireBundle},
		{name: "embedded_enable_subset", bundle: loadWireBundle, enable: []string{"version", "track", "untrack", "summary", "language"}},
		{name: "test_bundle_all", bundle: func(t *testing.T) *i18n.Bundle { return testBundle(t) }},
		{name: "operator_overrides", bundle: func(t *testing.T) *i18n.Bundle {
			return testBundle(t,
				withOverride("en", "slash.cmd.version", "poracle-version"),
				withOverride("en", "slash.cmd.track", "Bad Name"),
				withOverride("en", "slash.opt.track.pokemon", "species"),
				withOverride("en", "slash.opt.track.iv", "not valid"),
				withOverride("en", "slash.choice.raid.team.1", "Blue"),
				withOverride("de", "slash.cmd.raid", "Raid Kampf"),
				withOverride("de", "slash.desc.raid", "Einen Raid verfolgen"),
			)
		}},
		{name: "nil_bundle", bundle: func(*testing.T) *i18n.Bundle { return nil }},
	}
}

// TestCaptureDefinitionsWire regenerates the wire fixtures. Skipped unless
// UPDATE_DEFINITIONS_WIRE=1.
func TestCaptureDefinitionsWire(t *testing.T) {
	if os.Getenv("UPDATE_DEFINITIONS_WIRE") != "1" {
		t.Skip("set UPDATE_DEFINITIONS_WIRE=1 to regenerate")
	}
	bundleMsgs := buildWireBundleMessages()
	bdata, err := json.MarshalIndent(bundleMsgs, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wireBundleFixturePath, append(bdata, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	out := map[string]json.RawMessage{}
	names := []string{}
	for _, v := range wireVariants() {
		defs := AllDefinitions(v.bundle(t), v.enable)
		raw, err := json.Marshal(defs)
		if err != nil {
			t.Fatalf("marshal %s: %v", v.name, err)
		}
		out[v.name] = raw
		names = append(names, v.name)
	}
	sort.Strings(names)
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wireFixturePath, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("wrote %s variants=%v", wireFixturePath, names)
}
