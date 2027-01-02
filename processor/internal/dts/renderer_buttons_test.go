package dts

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/pokemon/poracleng/processor/internal/buttons"
	"github.com/pokemon/poracleng/processor/internal/webhook"
)

// buttonIDs returns the custom_ids of every button on a rendered message.
func buttonIDs(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var msg struct {
		Components []struct {
			Components []struct {
				CustomID string `json:"custom_id"`
			} `json:"components"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	var ids []string
	for _, row := range msg.Components {
		for _, b := range row.Components {
			ids = append(ids, b.CustomID)
		}
	}
	return ids
}

func buttonEntry(templateType, platform string) DTSEntry {
	return DTSEntry{
		Type: templateType, ID: "1", Platform: platform, Default: true,
		Template: map[string]any{"content": "{{name}}"},
		Buttons: []buttons.Def{
			{ID: "unsub", Label: "Unsubscribe", Action: "unsubscribe", Scope: "tracking"},
			{ID: "admin", Label: "Admin", ResponseText: "x", AppliesTo: []string{"dm"}, VisibleTo: buttons.VisibleAdmin},
			{ID: "boss", Label: "Boss", ResponseText: "x", ShowIf: "{{isBoss}}"},
			{ID: "any", Label: "Any", ResponseText: "x"},
		},
	}
}

// Every type except pokemon renders through renderGrouped. Users in one group
// share a render, but buttons depend on the recipient, so they must be
// attached per user.
func TestRenderAlertAttachesButtonsPerRecipient(t *testing.T) {
	for _, typ := range []string{"invasion", "incident", "raid", "egg", "quest", "lure", "nest", "gym", "fort-update", "maxbattle"} {
		t.Run(typ, func(t *testing.T) {
			r := newTestRenderer(t, []DTSEntry{buttonEntry(typ, "discord"), buttonEntry(typ, "telegram")})
			r.SetButtonsEnabled(true)
			r.isAdminRecipient = func(id string) bool { return id == "boss-user" }

			users := []webhook.MatchedUser{
				{ID: "user", Type: "discord:user", Language: "en"},
				{ID: "boss-user", Type: "discord:user", Language: "en"},
				{ID: "pinged", Type: "discord:user", Language: "en", Ping: "<@1>"},
				{ID: "chan", Type: "discord:channel", Language: "en"},
				{ID: "tg", Type: "telegram:user", Language: "en"},
			}
			want := map[string][]string{
				"user":      {CustomIDPrefix + "unsub", CustomIDPrefix + "any"},
				"boss-user": {CustomIDPrefix + "unsub", CustomIDPrefix + "admin", CustomIDPrefix + "any"},
				"pinged":    {CustomIDPrefix + "unsub", CustomIDPrefix + "any"},
				"chan":      {CustomIDPrefix + "any"},
				"tg":        nil,
			}

			jobs := r.RenderAlert(typ, map[string]any{"name": "Grunt", "isBoss": false}, nil, nil, users, nil, "ref", "")
			if len(jobs) != len(users) {
				t.Fatalf("got %d jobs, want %d", len(jobs), len(users))
			}
			for _, j := range jobs {
				if got := buttonIDs(t, j.Message); !reflect.DeepEqual(got, want[j.Target]) {
					t.Errorf("%s: buttons = %v, want %v", j.Target, got, want[j.Target])
				}
				if j.Target == "pinged" && parseMessage(t, j.Message)["content"] != "Grunt <@1>" {
					t.Errorf("ping lost: %s", j.Message)
				}
			}
		})
	}
}

func TestRenderAlertNoButtonsWhenDisabled(t *testing.T) {
	r := newTestRenderer(t, []DTSEntry{buttonEntry("invasion", "discord")})
	users := []webhook.MatchedUser{{ID: "user", Type: "discord:user", Language: "en"}}
	jobs := r.RenderAlert("invasion", map[string]any{"name": "Grunt"}, nil, nil, users, nil, "ref", "")
	if got := buttonIDs(t, jobs[0].Message); got != nil {
		t.Errorf("buttons = %v, want none", got)
	}
}

// Quest summaries are delivered without a snapshot, so a button on one could
// only ever answer "This alert has expired".
func TestRenderQuestSummaryHasNoButtons(t *testing.T) {
	r := newTestRenderer(t, []DTSEntry{buttonEntry("questSummary", "discord")})
	r.SetButtonsEnabled(true)
	users := []webhook.MatchedUser{{ID: "user", Type: "discord:user", Language: "en"}}
	jobs := r.RenderQuestSummary(map[string]any{"name": "Digest"}, users, nil, "ref", "")
	if got := buttonIDs(t, jobs[0].Message); got != nil {
		t.Errorf("buttons = %v, want none", got)
	}
}
