package mappers

import (
	"reflect"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordbot/slash/slashopt"
)

func TestSummaryMapperNoAlertType(t *testing.T) {
	_, err := Summary(slashopt.Invocation{})
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.summary.no_alert_type" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestSummaryMapperNoAction(t *testing.T) {
	_, err := Summary(opts{
		subgroup("quest"),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.summary.no_action" {
		t.Errorf("key=%q", me.Key)
	}
}

// /summary <alertType> show → bare alertType token; the text bot's
// SummaryCommand treats a bare alertType (no further args) as a status
// request and renders the current schedule + buffer count.
func TestSummaryMapperShow(t *testing.T) {
	tokens, err := Summary(opts{
		subgroup("quest", subopt("show")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"quest"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestSummaryMapperSettime(t *testing.T) {
	tokens, err := Summary(opts{
		subgroup("quest", subopt("settime", sopt("times", "weekday07:30-18:00"))),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"quest", "settime", "weekday07:30-18:00"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestSummaryMapperSettimeRequiresTimes(t *testing.T) {
	_, err := Summary(opts{
		subgroup("quest", subopt("settime")),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.summary.no_times" {
		t.Errorf("key=%q", me.Key)
	}
}

func TestSummaryMapperSettimeEmptyTimes(t *testing.T) {
	_, err := Summary(opts{
		subgroup("quest", subopt("settime", sopt("times", ""))),
	}.inv())
	if _, ok := err.(*MapperError); !ok {
		t.Fatalf("expected MapperError for empty times, got %v", err)
	}
}

func TestSummaryMapperCleartime(t *testing.T) {
	tokens, err := Summary(opts{
		subgroup("quest", subopt("cleartime")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"quest", "cleartime"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestSummaryMapperNow(t *testing.T) {
	tokens, err := Summary(opts{
		subgroup("quest", subopt("now")),
	}.inv())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"quest", "now"}
	if !reflect.DeepEqual(tokens, want) {
		t.Errorf("tokens=%v want %v", tokens, want)
	}
}

func TestSummaryMapperUnknownAction(t *testing.T) {
	_, err := Summary(opts{
		subgroup("quest", subopt("bogus")),
	}.inv())
	me, ok := err.(*MapperError)
	if !ok {
		t.Fatalf("expected MapperError, got %T", err)
	}
	if me.Key != "error.slash.summary.unknown_action" {
		t.Errorf("key=%q", me.Key)
	}
}

// A non-SubCommandGroup top-level option (e.g. someone hand-rolling an
// interaction) should be rejected up-front rather than silently
// producing wrong tokens.
func TestSummaryMapperWrongTopLevelType(t *testing.T) {
	_, err := Summary(opts{
		sopt("quest", "show"),
	}.inv())
	if _, ok := err.(*MapperError); !ok {
		t.Fatalf("expected MapperError, got %v", err)
	}
}

func TestLookupSummary(t *testing.T) {
	if Lookup("summary") == nil {
		t.Fatal("nil mapper for /summary")
	}
}
