package mappers

import "github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"

// tOpt is a test-side option node: a leaf value, a sub-command or a
// sub-command group. opts.inv flattens a list of them into an Invocation the
// way the dispatcher does.
type tOpt struct {
	name     string
	val      slashopt.Value
	sub      bool
	group    bool
	children []tOpt
}

type opts []tOpt

// sopt builds a string option.
func sopt(name, val string) tOpt {
	return tOpt{name: name, val: slashopt.Value{Type: slashopt.OptionString, Str: val}}
}

// iopt builds an integer option.
func iopt(name string, val int) tOpt {
	return tOpt{name: name, val: slashopt.Value{Type: slashopt.OptionInteger, Num: float64(val)}}
}

// bopt builds a boolean option.
func bopt(name string, val bool) tOpt {
	return tOpt{name: name, val: slashopt.Value{Type: slashopt.OptionBoolean, Bool: val}}
}

// subopt builds a sub-command carrying leaf options.
func subopt(name string, children ...tOpt) tOpt {
	return tOpt{name: name, sub: true, children: children}
}

// subgroup builds a sub-command group carrying child sub-commands.
func subgroup(name string, children ...tOpt) tOpt {
	return tOpt{name: name, group: true, children: children}
}

// inv flattens the options into an Invocation. Only the first group and
// first sub-command are honoured, as in the dispatcher.
func (o opts) inv() slashopt.Invocation {
	in := slashopt.Invocation{Options: map[string]slashopt.Value{}}
	list := []tOpt(o)
	if len(list) > 0 && list[0].group {
		in.Group = list[0].name
		list = list[0].children
	}
	if len(list) > 0 && list[0].sub {
		in.Sub = list[0].name
		list = list[0].children
	}
	for _, c := range list {
		if c.sub || c.group {
			continue
		}
		in.Options[c.name] = c.val
	}
	return in
}
