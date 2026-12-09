package disgoutil

import (
	"encoding/json"
	"testing"

	"github.com/disgoorg/disgo/discord"
)

func TestInteractionUser(t *testing.T) {
	decode := func(payload string) discord.ApplicationCommandInteraction {
		var i discord.ApplicationCommandInteraction
		if err := json.Unmarshal([]byte(payload), &i); err != nil {
			t.Fatal(err)
		}
		return i
	}
	data := `"data":{"id":"9","name":"version","type":1}`
	if u := InteractionUser(decode(`{"id":"1","type":2,"member":{"user":{"id":"30","username":"m"}},` + data + `}`)); u.ID != 30 {
		t.Errorf("member user = %+v", u)
	}
	if u := InteractionUser(decode(`{"id":"1","type":2,"user":{"id":"31","username":"u"},` + data + `}`)); u.ID != 31 {
		t.Errorf("user = %+v", u)
	}
	if u := InteractionUser(decode(`{"id":"1","type":2,` + data + `}`)); u.ID != 0 {
		t.Errorf("no user = %+v, want zero", u)
	}
	if u := InteractionUser(nil); u.ID != 0 {
		t.Errorf("nil interaction = %+v", u)
	}
}

func TestIDOrEmpty(t *testing.T) {
	if IDOrEmpty(0) != "" || IDOrEmpty(42) != "42" {
		t.Errorf("IDOrEmpty: %q %q", IDOrEmpty(0), IDOrEmpty(42))
	}
}
