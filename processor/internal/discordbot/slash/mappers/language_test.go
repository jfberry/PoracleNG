package mappers

import (
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestLanguageMapperEmpty(t *testing.T) {
	tokens, err := Language(slashopt.Invocation{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Errorf("expected empty, got %v", tokens)
	}
}

func TestLanguageMapperWithCode(t *testing.T) {
	in := opts{sopt("code", "DE")}.inv() //mixed case to verify lower-casing
	tokens, err := Language(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "de" {
		t.Errorf("expected [de], got %v", tokens)
	}
}

func TestLanguageMapperEmptyCodeString(t *testing.T) {
	in := opts{sopt("code", "")}.inv()
	tokens, err := Language(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Errorf("expected empty for empty-string code, got %v", tokens)
	}
}

func TestLookupLanguage(t *testing.T) {
	if Lookup("language") == nil {
		t.Fatal("nil mapper for /language")
	}
}
