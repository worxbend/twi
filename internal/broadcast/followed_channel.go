package broadcast

import (
	"context"
	"time"
)

// FollowedChannel is one channel the authenticated user follows, as reported
// by Twitch Helix "Get Followed Channels" (sorted most-recently-followed
// first).
type FollowedChannel struct {
	BroadcasterID    string
	BroadcasterLogin string
	BroadcasterName  string
	FollowedAt       time.Time
}

// FollowedChannelList is a follow list as far as the lookup read it.
type FollowedChannelList struct {
	Channels []FollowedChannel
	// Partial reports that the lookup stopped before the last page (a page
	// cap, a timeout, or a pagination guard), so Channels holds only part of
	// the follow list.
	Partial bool
}

// FollowedChannelLookup resolves the channels a user follows. Requires the
// user:read:follows scope, granted by the user for their own account.
type FollowedChannelLookup interface {
	GetFollowedChannels(ctx context.Context, userID string) (FollowedChannelList, error)
}
