package slashopt

import "testing"

func TestValueGetters(t *testing.T) {
	if (Value{Type: OptionString, Str: "x"}).String() != "x" {
		t.Error("String")
	}
	if (Value{Type: OptionInteger, Num: 90}).Int() != 90 {
		t.Error("Int")
	}
}

func TestValueIsZero(t *testing.T) {
	cases := []struct {
		v    Value
		want bool
	}{
		{Value{Type: OptionString}, true},
		{Value{Type: OptionString, Str: "a"}, false},
		{Value{Type: OptionInteger, Num: 0}, true},
		{Value{Type: OptionInteger, Num: -1}, true},
		{Value{Type: OptionInteger, Num: 1}, false},
		{Value{Type: OptionBoolean}, true},
		{Value{Type: OptionBoolean, Bool: true}, false},
		{Value{}, true},
	}
	for i, c := range cases {
		if got := c.v.IsZero(); got != c.want {
			t.Errorf("case %d: IsZero=%v want %v", i, got, c.want)
		}
	}
}

func TestInvocationGet(t *testing.T) {
	inv := Invocation{Options: map[string]Value{"a": {Type: OptionString, Str: "x"}}}
	if v, ok := inv.Get("a"); !ok || v.Str != "x" {
		t.Error("Get present")
	}
	if _, ok := inv.Get("b"); ok {
		t.Error("Get absent")
	}
	if inv.String("b") != "" || inv.String("a") != "x" {
		t.Error("String")
	}
}
