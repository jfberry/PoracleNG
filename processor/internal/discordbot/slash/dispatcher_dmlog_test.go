package slash

import (
	"testing"
)

// TestFormatInvocation_DMLog pins the wire format used in DM log entries.
// Three shapes cover the full slash vocabulary:
//
//   - flat options (/track iv:90 pokemon:pikachu, options sorted by name)
//   - sub-command with options (/info pokemon name:pikachu)
//   - bare sub-command (/info rarity)
//
// If this format ever changes, an admin reading historical log entries
// will see a discontinuity; pinning it makes that intentional.
func TestFormatInvocation_DMLog(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{
			name: "flat options",
			data: `{"id":"9","name":"track","type":1,"options":[
				{"name":"pokemon","type":3,"value":"pikachu"},
				{"name":"iv","type":4,"value":90}]}`,
			want: "/track iv:90 pokemon:pikachu",
		},
		{
			name: "sub-command with options",
			data: `{"id":"9","name":"info","type":1,"options":[
				{"name":"pokemon","type":1,"options":[{"name":"name","type":3,"value":"pikachu"}]}]}`,
			want: "/info pokemon name:pikachu",
		},
		{
			name: "bare sub-command",
			data: `{"id":"9","name":"info","type":1,"options":[{"name":"rarity","type":1}]}`,
			want: "/info rarity",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatInvocation(invocationFromDisgo(slashData(t, tc.data)))
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
