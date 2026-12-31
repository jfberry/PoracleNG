package disgoutil

import "github.com/disgoorg/disgo/discord"

// InteractionUser returns the user who invoked i, or the zero User when the
// payload carried neither user nor member: disgo's Interaction.User() would
// dereference a nil member and panic.
func InteractionUser(i discord.Interaction) (u discord.User) {
	if i == nil {
		return discord.User{}
	}
	if m := i.Member(); m != nil {
		return m.User
	}
	defer func() {
		if recover() != nil {
			u = discord.User{}
		}
	}()
	return i.User()
}
