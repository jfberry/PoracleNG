package bot_test

import (
	"sort"
	"strings"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/bot"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/mappers"
	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

// TestSlashTextParity exercises each parity fixture through the slash mapper
// and asserts the produced token set matches the fixture's expected tokens.
//
// Text-side parity is not asserted by this runner — full text parsing requires
// a wired-up Parser + bundle + admin lists, which the text bot's own tests
// already cover. This runner pins the slash mapper outputs so they cannot
// silently drift from the text bot's accepted token grammar.
func TestSlashTextParity(t *testing.T) {
	fixtures, err := bot.LoadParityFixtures("testdata/parity.yaml")
	if err != nil {
		t.Fatal(err)
	}

	for _, fix := range fixtures {
		t.Run(fix.Name, func(t *testing.T) {
			mapper := mappers.Lookup(fix.Slash.Name)
			if mapper == nil {
				t.Fatalf("no mapper for %q", fix.Slash.Name)
			}
			tokens, err := mapper(invocationFromMap(fix.Slash.Options))
			if err != nil {
				t.Fatalf("mapper error: %v", err)
			}
			assertTokensEqual(t, fix.ExpectedTokens, tokens, "slash mapper output")
		})
	}
}

// invocationFromMap converts a YAML option map into the flat Invocation the
// mappers consume.
//
// Encoding conventions:
//
//   - A top-level key "foo" with a scalar value is a leaf option of
//     inferred type.
//   - A dotted key "sub.opt" is option "opt" of sub-command "sub".
//   - A double-dotted key "group.sub.opt" is option "opt" of sub-command
//     "sub" in sub-command group "group" (used by /summary).
//   - A key whose string value is exactly "_bare" is a bare sub-command
//     (no options). Used for /area show, /profile list.
//   - A key "group.sub" with value "_bare" is a bare sub-command nested
//     under a group.
//
// Type inference for scalar values follows YAML unmarshal defaults:
//   - bool -> OptionBoolean
//   - int / int64 / float64 -> OptionInteger
//   - string -> OptionString
//
// The fixtures name at most one sub-command, so the first group and sub
// found (keys are walked in sorted order) set Group and Sub.
func invocationFromMap(m map[string]any) slashopt.Invocation {
	inv := slashopt.Invocation{Options: map[string]slashopt.Value{}}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		v := m[k]
		bare := false
		if s, ok := v.(string); ok && s == "_bare" {
			bare = true
		}
		parts := strings.Split(k, ".")
		switch {
		case len(parts) >= 3:
			// group.sub.opt
			setScope(&inv, parts[0], parts[1])
			inv.Options[parts[2]] = buildValue(v)
		case len(parts) == 2 && bare:
			// Either a bare sub-command inside a group ("group.sub"), or a
			// bare top-level sub-command written with a dot. The fixtures
			// only use the former.
			setScope(&inv, parts[0], parts[1])
		case len(parts) == 2:
			setScope(&inv, "", parts[0])
			inv.Options[parts[1]] = buildValue(v)
		case bare:
			setScope(&inv, "", k)
		default:
			inv.Options[k] = buildValue(v)
		}
	}
	return inv
}

// setScope records the first group / sub-command seen.
func setScope(inv *slashopt.Invocation, group, sub string) {
	if inv.Group == "" {
		inv.Group = group
	}
	if inv.Sub == "" {
		inv.Sub = sub
	}
}

// buildValue infers an option type from a value's Go type.
func buildValue(v any) slashopt.Value {
	switch val := v.(type) {
	case bool:
		return slashopt.Value{Type: slashopt.OptionBoolean, Bool: val}
	case int:
		return slashopt.Value{Type: slashopt.OptionInteger, Num: float64(val)}
	case int64:
		return slashopt.Value{Type: slashopt.OptionInteger, Num: float64(val)}
	case float64:
		return slashopt.Value{Type: slashopt.OptionInteger, Num: val}
	case string:
		return slashopt.Value{Type: slashopt.OptionString, Str: val}
	}
	// Fall back to an empty string rather than dropping the option
	// silently — surfaces fixture authoring mistakes.
	return slashopt.Value{Type: slashopt.OptionString}
}

// assertTokensEqual compares two token slices as multisets (order-insensitive)
// so fixture authors don't need to track mapper emit order.
func assertTokensEqual(t *testing.T, want, got []string, label string) {
	t.Helper()
	wantSorted := append([]string{}, want...)
	gotSorted := append([]string{}, got...)
	sort.Strings(wantSorted)
	sort.Strings(gotSorted)
	if len(wantSorted) != len(gotSorted) {
		t.Errorf("%s: token-count want=%d got=%d (want=%v got=%v)", label, len(wantSorted), len(gotSorted), want, got)
		return
	}
	for i := range wantSorted {
		if wantSorted[i] != gotSorted[i] {
			t.Errorf("%s: token mismatch at sorted-index %d: want=%q got=%q (want=%v got=%v)", label, i, wantSorted[i], gotSorted[i], want, got)
			return
		}
	}
}
