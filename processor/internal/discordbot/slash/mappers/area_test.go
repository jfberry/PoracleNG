package mappers

import (
	"reflect"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestAreaMapperNoSubcommand(t *testing.T) {
	_, err := Area(slashopt.Invocation{})
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.area.no_subcommand" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestAreaMapperAddRequiresArea(t *testing.T) {
	_, err := Area(opts{
		subopt("add"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.area.no_area" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestAreaMapperAdd(t *testing.T) {
	tokens, err := Area(opts{
		subopt("add", sopt("area", "London")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"add", "London"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestAreaMapperRemove(t *testing.T) {
	tokens, err := Area(opts{
		subopt("remove", sopt("area", "Paris")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"remove", "Paris"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestAreaMapperRemoveRequiresArea(t *testing.T) {
	_, err := Area(opts{
		subopt("remove"),
	}.inv())
	if _, ok := err.(*MapperError); !ok {
		t.Fatalf("expected MapperError, got %v", err)
	}
}

func TestAreaMapperShowEmitsNoTokens(t *testing.T) {
	tokens, err := Area(opts{
		subopt("show"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Errorf("show should emit no tokens, got %v", tokens)
	}
}

func TestAreaMapperListEmitsListToken(t *testing.T) {
	tokens, err := Area(opts{
		subopt("list"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "list" {
		t.Errorf("expected [list], got %v", tokens)
	}
}

func TestAreaMapperOverviewEmitsOverviewToken(t *testing.T) {
	tokens, err := Area(opts{
		subopt("overview"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0] != "overview" {
		t.Errorf("expected [overview], got %v", tokens)
	}
}

func TestAreaMapperUnknownSubcommand(t *testing.T) {
	_, err := Area(opts{
		subopt("bogus"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.area.unknown_subcommand" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestLookupArea(t *testing.T) {
	if Lookup("area") == nil {
		t.Fatal("nil mapper for /area")
	}
}

func TestAreaMapperAddSplitsCommaList(t *testing.T) {
	tokens, err := Area(opts{
		subopt("add", sopt("area", "London,Paris")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"add", "London", "Paris"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestAreaMapperRemoveSplitsCommaList(t *testing.T) {
	tokens, err := Area(opts{
		subopt("remove", sopt("area", "London,Paris")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"remove", "London", "Paris"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

// Area names keep their internal spaces; only the separators are stripped.
func TestAreaMapperTrimsSegmentsAndDropsEmpties(t *testing.T) {
	tokens, err := Area(opts{
		subopt("add", sopt("area", " Gent Centrum , , London ")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"add", "Gent Centrum", "London"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestAreaMapperRejectsSeparatorsOnly(t *testing.T) {
	_, err := Area(opts{
		subopt("add", sopt("area", " , ")),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.area.no_area" {
		t.Errorf("key=%q", me.Key)
	}
}
