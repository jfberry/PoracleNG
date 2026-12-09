package mappers

import (
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestTrackedMapper(t *testing.T) {
	tokens, err := Tracked(slashopt.Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Errorf("expected empty, got %v", tokens)
	}
}

func TestLookupTracked(t *testing.T) {
	if Lookup("tracked") == nil {
		t.Fatal("nil mapper for /tracked")
	}
}
