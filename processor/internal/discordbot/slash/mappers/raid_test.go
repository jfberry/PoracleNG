package mappers

import (
	"reflect"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestRaidMapperNeitherBossNorLevel(t *testing.T) {
	_, err := Raid(slashopt.Invocation{})
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected *MapperError, got %T", err)
	}
	if me.Key != "error.slash.raid.need_boss_or_level" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestRaidMapperBossAndLevel(t *testing.T) {
	_, err := Raid(opts{
		sopt("boss", "Mewtwo"),
		sopt("level", "5"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected *MapperError, got %T", err)
	}
	if me.Key != "error.slash.raid.boss_and_level" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestRaidMapperBossOnly(t *testing.T) {
	tokens, err := Raid(opts{
		sopt("boss", "Mewtwo"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"mewtwo"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestRaidMapperLevelOnly(t *testing.T) {
	tokens, err := Raid(opts{
		sopt("level", "5"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(tokens, []string{"5"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestRaidMapperLevelLowercased(t *testing.T) {
	tokens, _ := Raid(opts{
		sopt("level", "Legendary"),
	}.inv())
	if !reflect.DeepEqual(tokens, []string{"legendary"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestRaidMapperTeam(t *testing.T) {
	cases := []struct {
		teamVal int
		want    string
	}{
		{0, "harmony"},
		{1, "mystic"},
		{2, "valor"},
		{3, "instinct"},
	}
	for _, c := range cases {
		tokens, err := Raid(opts{
			sopt("level", "5"),
			iopt("team", c.teamVal),
		}.inv())
		if err != nil {
			t.Fatalf("team=%d: %v", c.teamVal, err)
		}
		want := []string{"5", c.want}
		if !reflect.DeepEqual(tokens, want) {
			t.Errorf("team=%d: tokens=%v want %v", c.teamVal, tokens, want)
		}
	}
}

func TestRaidMapperDistance(t *testing.T) {
	tokens, _ := Raid(opts{
		sopt("level", "5"),
		iopt("distance", 750),
	}.inv())
	want := []string{"5", "d750"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestRaidMapperClean(t *testing.T) {
	tokens, _ := Raid(opts{
		sopt("level", "5"),
		bopt("clean", true),
	}.inv())
	if !reflect.DeepEqual(tokens, []string{"5", "clean"}) {
		t.Errorf("tokens=%v", tokens)
	}
}

func TestRaidMapperTemplate(t *testing.T) {
	tokens, _ := Raid(opts{
		sopt("boss", "mewtwo"),
		sopt("template", "rsvp"),
	}.inv())
	want := []string{"mewtwo", "template:rsvp"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestRaidMapperAllOptions(t *testing.T) {
	tokens, err := Raid(opts{
		sopt("level", "mega"),
		iopt("team", 2),
		iopt("distance", 1000),
		bopt("clean", true),
		sopt("template", "fancy"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"mega", "valor", "d1000", "clean", "template:fancy"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestRaidMapperLocationAreas(t *testing.T) {
	tokens, err := Raid(opts{
		sopt("boss", "mewtwo"),
		sopt("location", "Work"),
		sopt("areas", "london"),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"mewtwo", "location:Work", "area:london"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestRaidMapper_Costume(t *testing.T) {
	tokens, err := Raid(opts{
		sopt("boss", "pikachu"),
		sopt("costume", "1"),
	}.inv())
	if err != nil {
		t.Fatalf("Raid mapper error: %v", err)
	}
	if !reflect.DeepEqual(tokens, []string{"pikachu", "costume:1"}) {
		t.Errorf("tokens=%v, want [pikachu costume:1]", tokens)
	}
}

func TestRaidMapper_Form(t *testing.T) {
	tokens, err := Raid(opts{
		sopt("boss", "pikachu"),
		sopt("form", "alolan"),
	}.inv())
	if err != nil {
		t.Fatalf("Raid mapper error: %v", err)
	}
	if !reflect.DeepEqual(tokens, []string{"pikachu", "form:alolan"}) {
		t.Errorf("tokens=%v, want [pikachu form:alolan]", tokens)
	}
}

func TestLookupRaid(t *testing.T) {
	if Lookup("raid") == nil {
		t.Fatal("nil mapper for /raid")
	}
}

func TestRaidMapperEdit(t *testing.T) {
	tokens, _ := Raid(opts{
		sopt("level", "5"),
		sopt("clean", "yes"),
		sopt("edit", "yes"),
	}.inv())
	if !reflect.DeepEqual(tokens, []string{"5", "clean", "edit"}) {
		t.Errorf("tokens=%v", tokens)
	}
}
