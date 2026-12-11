// Package slashopt holds the library-independent shape of a slash command
// invocation. It is a leaf package so the mappers can use it without an
// import cycle.
package slashopt

// OptionType is the Discord numeric option type.
type OptionType int

// Discord option types used by Poracle's slash commands.
const (
	OptionString  OptionType = 3
	OptionInteger OptionType = 4
	OptionBoolean OptionType = 5
)

// Value is one leaf option value.
type Value struct {
	Type OptionType
	Str  string  // string options; also the raw text of a focused non-string option
	Num  float64 // integer options (Discord sends JSON numbers)
	Bool bool
}

// String returns the string value.
func (v Value) String() string { return v.Str }

// Int returns the integer value.
func (v Value) Int() int64 { return int64(v.Num) }

// IsZero reports whether the value is empty: "" for strings, <= 0 for
// integers, false for booleans. Any other type is zero.
func (v Value) IsZero() bool {
	switch v.Type {
	case OptionString:
		return v.Str == ""
	case OptionInteger:
		return int64(v.Num) <= 0
	case OptionBoolean:
		return !v.Bool
	}
	return true
}

// Invocation is a flattened slash command invocation.
type Invocation struct {
	Command string           // top-level command name as Discord sends it (canonical)
	Group   string           // subcommand group name, "" if none
	Sub     string           // subcommand name, "" if none
	Options map[string]Value // leaf options of the invoked (sub)command, by name
	Focused string           // name of the focused option (autocomplete only), "" otherwise
}

// Get returns the named option.
func (i Invocation) Get(name string) (Value, bool) {
	v, ok := i.Options[name]
	return v, ok
}

// String returns the named option's string value, "" when absent.
func (i Invocation) String(name string) string {
	return i.Options[name].Str
}
