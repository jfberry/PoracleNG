package mappers

import (
	"reflect"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestProfileMapperNoSubcommand(t *testing.T) {
	_, err := Profile(slashopt.Invocation{})
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.no_subcommand" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestProfileMapperList(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("list"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	// "list" maps to arg.list which the text bot's ProfileCommand handles
	// as listProfiles.
	if !reflect.DeepEqual(tokens, []string{"list"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestProfileMapperChange(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("change", sopt("name", "weekend")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"switch", "weekend"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestProfileMapperChangeRequiresName(t *testing.T) {
	_, err := Profile(opts{
		subopt("change"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.no_name" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestProfileMapperCreate(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("create", sopt("name", "holiday")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"add", "holiday"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestProfileMapperCreateRequiresName(t *testing.T) {
	_, err := Profile(opts{
		subopt("create"),
	}.inv())
	if _, ok := err.(*MapperError); !ok {
		t.Fatalf("expected MapperError, got %v", err)
	}
}

func TestProfileMapperDelete(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("delete", sopt("name", "spring")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"remove", "spring"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestProfileMapperDeleteRequiresName(t *testing.T) {
	_, err := Profile(opts{
		subopt("delete"),
	}.inv())
	if _, ok := err.(*MapperError); !ok {
		t.Fatalf("expected MapperError, got %v", err)
	}
}

func TestProfileMapperUnknownSubcommand(t *testing.T) {
	_, err := Profile(opts{
		subopt("bogus", sopt("name", "x")),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.unknown_subcommand" {
		t.Errorf("key=%q", me.Key)
	}
}

// /profile settime — single arg with the whole time-range string, passed
// verbatim. The bot's ParseSettimeArg tokenises commas internally, so we
// do NOT split on whitespace/commas here.
func TestProfileMapperSettime(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("settime", sopt("times", "weekday07:30-18:00,sat09:00")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"settime", "weekday07:30-18:00,sat09:00"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestProfileMapperSettimeRequiresTimes(t *testing.T) {
	_, err := Profile(opts{
		subopt("settime"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.no_times" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestProfileMapperSettimeEmptyTimes(t *testing.T) {
	_, err := Profile(opts{
		subopt("settime", sopt("times", "")),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.no_times" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestProfileMapperCleartime(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("cleartime"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"cleartime"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestProfileMapperCopyto(t *testing.T) {
	tokens, err := Profile(opts{
		subopt("copyto", sopt("profile", "holiday")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"copyto", "holiday"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestProfileMapperCopytoRequiresTarget(t *testing.T) {
	_, err := Profile(opts{
		subopt("copyto"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.no_target" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestProfileMapperCopytoEmptyTarget(t *testing.T) {
	_, err := Profile(opts{
		subopt("copyto", sopt("profile", "")),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.profile.no_target" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestLookupProfile(t *testing.T) {
	if Lookup("profile") == nil {
		t.Fatal("nil mapper for /profile")
	}
}
