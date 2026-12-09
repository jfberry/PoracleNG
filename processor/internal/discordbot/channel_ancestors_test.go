package discordbot

import (
	"testing"

	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

type fakeChannels map[string]*discordroles.Channel

func (f fakeChannels) stateChannel(id string) (*discordroles.Channel, error) {
	if ch, ok := f[id]; ok {
		return ch, nil
	}
	return nil, errChannelNotCached
}

func (f fakeChannels) apiChannel(id string) (*discordroles.Channel, error) {
	return nil, errChannelNotCached
}

func TestChannelAncestors(t *testing.T) {
	chans := fakeChannels{
		"cat":    {ID: "cat"},
		"text":   {ID: "text", ParentID: "cat"},
		"thread": {ID: "thread", ParentID: "text"},
		"loose":  {ID: "loose"},
	}
	cases := map[string][]string{
		"text":    {"cat"},
		"thread":  {"text", "cat"},
		"loose":   nil,
		"unknown": nil,
	}
	for id, want := range cases {
		got := ancestorsVia(chans, id)
		if len(got) != len(want) {
			t.Errorf("%s: got %v, want %v", id, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s: got %v, want %v", id, got, want)
			}
		}
	}
}
