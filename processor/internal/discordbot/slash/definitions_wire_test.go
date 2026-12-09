package slash

import (
	"encoding/json"
	"os"
	"reflect"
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

// normaliseWire strips the encoding differences that don't change what
// Discord receives: absent vs null vs empty string/array/object vs false
// (discordgo sent "required":false, "choices":null, "options":null and
// omitted an empty description; disgo omits or sends ""). Numbers are kept,
// including 0, since choice values such as team 0 are meaningful.
func normaliseWire(v any) (any, bool) {
	switch x := v.(type) {
	case nil:
		return nil, false
	case bool:
		return x, x
	case string:
		return x, x != ""
	case []any:
		out := make([]any, 0, len(x))
		for _, e := range x {
			if n, ok := normaliseWire(e); ok {
				out = append(out, n)
			}
		}
		return out, len(out) > 0
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if n, ok := normaliseWire(e); ok {
				out[k] = n
			}
		}
		return out, len(out) > 0
	}
	return v, true
}

// normaliseCommands normalises a marshalled command list. At the top level
// only, an explicit "type": 1 is dropped: discordgo omitted the command type
// (zero value) while disgo's SlashCommandCreate always sends 1, and Discord
// treats a missing type as 1 (CHAT_INPUT). Any other type value is kept and
// would fail the comparison.
func normaliseCommands(t *testing.T, raw []byte) []any {
	t.Helper()
	var cmds []any
	if err := json.Unmarshal(raw, &cmds); err != nil {
		t.Fatalf("unmarshal commands: %v", err)
	}
	out := make([]any, len(cmds))
	for i, c := range cmds {
		if m, ok := c.(map[string]any); ok {
			if typ, ok := m["type"].(float64); ok && typ == 1 {
				delete(m, "type")
			}
		}
		n, _ := normaliseWire(c)
		out[i] = n
	}
	return out
}

func commandName(c any) string {
	if m, ok := c.(map[string]any); ok {
		if n, ok := m["name"].(string); ok {
			return n
		}
	}
	return "?"
}

// TestDefinitionsWireEquivalent proves the disgo definitions send the same
// payload the discordgo definitions did, for every captured variant.
func TestDefinitionsWireEquivalent(t *testing.T) {
	data, err := os.ReadFile(wireFixturePath)
	if err != nil {
		t.Fatalf("read %s: %v", wireFixturePath, err)
	}
	var captured map[string]json.RawMessage
	if err := json.Unmarshal(data, &captured); err != nil {
		t.Fatalf("parse %s: %v", wireFixturePath, err)
	}
	variants := wireVariants()
	if len(captured) != len(variants) {
		t.Errorf("fixture has %d variants, test defines %d", len(captured), len(variants))
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			want, ok := captured[v.name]
			if !ok {
				t.Fatalf("variant %q missing from fixture", v.name)
			}
			got, err := json.Marshal(AllDefinitions(v.bundle(t), v.enable))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			wantCmds := normaliseCommands(t, want)
			gotCmds := normaliseCommands(t, got)
			if len(wantCmds) != len(gotCmds) {
				t.Fatalf("command count: want %d, got %d", len(wantCmds), len(gotCmds))
			}
			for i := range wantCmds {
				if !reflect.DeepEqual(wantCmds[i], gotCmds[i]) {
					w, _ := json.MarshalIndent(wantCmds[i], "", "  ")
					g, _ := json.MarshalIndent(gotCmds[i], "", "  ")
					t.Errorf("command %d (%s) differs:\nwant:\n%s\ngot:\n%s", i, commandName(wantCmds[i]), w, g)
				}
			}
		})
	}
}

// TestNormaliseWireKeepsMeaningfulValues guards the normaliser itself: it
// must not hide a real change (a zero choice value, a true flag, a name).
func TestNormaliseWireKeepsMeaningfulValues(t *testing.T) {
	a := normaliseCommands(t, []byte(`[{"name":"x","options":[{"type":4,"name":"team","required":true,"choices":[{"name":"Harmony","value":0}]}]}]`))
	b := normaliseCommands(t, []byte(`[{"name":"x","options":[{"type":4,"name":"team","required":false,"choices":[{"name":"Harmony","value":0}]}]}]`))
	if reflect.DeepEqual(a, b) {
		t.Error("required true vs false must differ")
	}
	c := normaliseCommands(t, []byte(`[{"name":"x","options":[{"type":4,"name":"team","choices":[{"name":"Harmony"}]}]}]`))
	d := normaliseCommands(t, []byte(`[{"name":"x","options":[{"type":4,"name":"team","choices":[{"name":"Harmony","value":0}]}]}]`))
	if reflect.DeepEqual(c, d) {
		t.Error("a zero choice value must not be dropped")
	}
	e := normaliseCommands(t, []byte(`[{"type":2,"name":"x"}]`))
	f := normaliseCommands(t, []byte(`[{"name":"x"}]`))
	if reflect.DeepEqual(e, f) {
		t.Error("a non-slash top-level type must not be dropped")
	}
	g := normaliseCommands(t, []byte(`[{"type":1,"name":"x","description":"","options":null}]`))
	h := normaliseCommands(t, []byte(`[{"name":"x"}]`))
	if !reflect.DeepEqual(g, h) {
		t.Error("type 1, empty description and null options must normalise away")
	}
}
