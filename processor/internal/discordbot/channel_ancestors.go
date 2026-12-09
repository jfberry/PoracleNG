package discordbot

import (
	"errors"

	"github.com/pokemon/poracleng/processor/internal/discordroles"
)

// errChannelNotCached is a cache miss in stateChannel.
var errChannelNotCached = errors.New("channel not cached")

// channelLookup is what channelAncestors needs: the gateway cache first, the
// REST API as a fallback.
type channelLookup interface {
	stateChannel(id string) (*discordroles.Channel, error)
	apiChannel(id string) (*discordroles.Channel, error)
}

type sessionChannels struct {
	b *Bot
}

func (c sessionChannels) stateChannel(id string) (*discordroles.Channel, error) {
	ch, ok := c.b.cachedChannel(id)
	if !ok {
		return nil, errChannelNotCached
	}
	return &discordroles.Channel{ID: ch.ID, ParentID: ch.ParentID}, nil
}

// apiChannel reads the channel over disgo REST. An ID that is not a snowflake
// fails with errUnknownID and no request, so the walk stops there.
func (c sessionChannels) apiChannel(id string) (*discordroles.Channel, error) {
	ch, err := c.b.fetchChannel(id)
	if err != nil {
		return nil, err
	}
	return &discordroles.Channel{ID: ch.ID, ParentID: ch.ParentID}, nil
}

// channelAncestors returns the IDs above a guild channel that delegated
// administration can be keyed on: a text channel's category, or a thread's
// parent channel and that channel's category. PoracleJS matched the
// category (channel.parentId); NG passed nothing, so category-keyed
// delegation never granted access (#286).
func channelAncestors(b *Bot, channelID string) []string {
	if b == nil || b.rest == nil {
		return nil
	}
	return ancestorsVia(sessionChannels{b: b}, channelID)
}

func ancestorsVia(l channelLookup, channelID string) []string {
	var out []string
	id := channelID
	// A thread's parent is a channel whose parent is a category: two hops
	// cover every case.
	for range 2 {
		ch := lookupChannel(l, id)
		if ch == nil || ch.ParentID == "" {
			break
		}
		out = append(out, ch.ParentID)
		id = ch.ParentID
	}
	return out
}

func lookupChannel(l channelLookup, id string) *discordroles.Channel {
	if ch, err := l.stateChannel(id); err == nil && ch != nil {
		return ch
	}
	if ch, err := l.apiChannel(id); err == nil {
		return ch
	}
	return nil
}
