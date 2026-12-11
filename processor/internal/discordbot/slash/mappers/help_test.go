package mappers

import (
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestHelpMapperEmpty(t *testing.T) {
	tokens, err := Help(slashopt.Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Errorf("expected empty, got %v", tokens)
	}
}

func TestHelpMapperWithTopic(t *testing.T) {
	in := opts{sopt("topic", "Track")}.inv() //mixed case to verify lower-casing
	tokens, err := Help(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "track" {
		t.Errorf("expected [track], got %v", tokens)
	}
}

func TestHelpMapperEmptyTopicString(t *testing.T) {
	in := opts{sopt("topic", "")}.inv()
	tokens, err := Help(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Errorf("expected empty for empty-string topic, got %v", tokens)
	}
}

func TestLookupHelp(t *testing.T) {
	if Lookup("help") == nil {
		t.Fatal("nil mapper for /help")
	}
}
