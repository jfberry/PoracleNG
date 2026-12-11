package disgoutil

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestJSONEmbed_AllFields(t *testing.T) {
	in := &JSONEmbed{
		URL: "https://u", Type: "rich", Title: "t", Description: "d",
		Timestamp: "2026-01-02T03:04:05.678Z", Color: 0xabcdef,
		Footer:    &JSONEmbedFooter{Text: "f", IconURL: "fi", ProxyIconURL: "fp"},
		Image:     &JSONEmbedMedia{URL: "i", ProxyURL: "ip", Width: 1, Height: 2},
		Thumbnail: &JSONEmbedMedia{URL: "th", ProxyURL: "tp", Width: 3, Height: 4},
		Video:     &JSONEmbedMedia{URL: "v", Width: 5, Height: 6},
		Provider:  &JSONEmbedProvider{URL: "pu", Name: "pn"},
		Author:    &JSONEmbedAuthor{URL: "au", Name: "an", IconURL: "ai", ProxyIconURL: "ap"},
		Fields: []*JSONEmbedField{
			{Name: "n1", Value: "v1", Inline: true},
			{Name: "n2", Value: "v2"},
		},
	}
	out := in.Embed()

	// The JSON Discord receives must carry the same values.
	gotJSON, _ := json.Marshal(out)
	wantJSON, _ := json.Marshal(in)
	var got, want map[string]any
	json.Unmarshal(gotJSON, &got)
	json.Unmarshal(wantJSON, &want)
	ts, _ := time.Parse(time.RFC3339, want["timestamp"].(string))
	gotTS, _ := time.Parse(time.RFC3339, got["timestamp"].(string))
	if !ts.Equal(gotTS) {
		t.Errorf("timestamp %v, want %v", got["timestamp"], want["timestamp"])
	}
	delete(got, "timestamp")
	delete(want, "timestamp")
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("embed JSON\n got %s\nwant %s", g, w)
	}
}

func TestJSONEmbed_BadTimestampDropsOnlyTimestamp(t *testing.T) {
	out := (&JSONEmbed{Title: "t", Timestamp: "yesterday"}).Embed()
	if out.Title != "t" || out.Timestamp != nil {
		t.Errorf("embed = %+v", out)
	}
}

func TestJSONEmbed_TimestampLayouts(t *testing.T) {
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, in := range []string{"2026-01-02T03:04:05Z", "2026-01-02T05:04:05+0200", "2026-01-02T03:04:05"} {
		out := (&JSONEmbed{Timestamp: in}).Embed()
		if out.Timestamp == nil || !out.Timestamp.Equal(want) {
			t.Errorf("timestamp %q → %v, want %v", in, out.Timestamp, want)
		}
	}
}

func TestJSONEmbed_EmptyFooterOmitted(t *testing.T) {
	out := (&JSONEmbed{Footer: &JSONEmbedFooter{IconURL: "i"}}).Embed()
	if out.Footer != nil {
		t.Errorf("footer = %+v, want nil", out.Footer)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "footer") {
		t.Errorf("embed JSON has a footer: %s", raw)
	}
}

func TestDecodeEmbeds(t *testing.T) {
	e, ok := DecodeEmbed(json.RawMessage(`{"title":"x","timestamp":"2026-01-02T03:04:05","fields":[{"name":"a","value":"b","inline":true}]}`))
	if !ok || e.Title != "x" || e.Timestamp == nil || len(e.Fields) != 1 || e.Fields[0].Inline == nil {
		t.Errorf("DecodeEmbed = %+v, %v", e, ok)
	}
	if _, ok := DecodeEmbed(json.RawMessage(`{"color":"#fff"}`)); ok {
		t.Error("a string color must fail the decode")
	}
	list, ok := DecodeEmbeds(json.RawMessage(`[{"title":"A"},null,{"title":"B"}]`))
	if !ok || len(list) != 2 || list[1].Title != "B" {
		t.Errorf("DecodeEmbeds = %+v, %v", list, ok)
	}
	if _, ok := DecodeEmbeds(json.RawMessage(`{}`)); ok {
		t.Error("an object is not an embed list")
	}
}
