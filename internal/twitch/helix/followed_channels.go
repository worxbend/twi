package helix

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

const (
	followedChannelsPageLimit = 100
	// maxFollowedChannelPages bounds how far the cursor is followed. Twitch
	// returns 100 channels per page, so this covers 1000 follows; the
	// /channels picker is a search box, not a complete directory, and an
	// unbounded loop would hang the picker for accounts that follow
	// thousands of channels.
	maxFollowedChannelPages = 10
)

// FollowedChannelsClient resolves the authenticated user's follow list
// through Twitch Helix "Get Followed Channels".
type FollowedChannelsClient struct {
	endpoint string
	transport
}

var _ broadcast.FollowedChannelLookup = (*FollowedChannelsClient)(nil)

// NewFollowedChannelsClient creates a FollowedChannelLookup backed by
// Twitch Helix HTTP. The returned client performs no network I/O until
// GetFollowedChannels is called.
func NewFollowedChannelsClient(cfg ClientConfig) *FollowedChannelsClient {
	return &FollowedChannelsClient{
		endpoint:  endpointOrDefault(cfg.Endpoint, defaultHelixFollowedChannelsURL),
		transport: newTransport(cfg),
	}
}

// followedChannelsLabels reports every Get Followed Channels failure. A 401
// means the token lacks user:read:follows, which the picker tells apart.
var followedChannelsLabels = errorLabels{
	action:   "get Twitch followed channels",
	subject:  "followed channels",
	endpoint: "Get Followed Channels",

	channelAPIReasons: map[int]broadcast.ChannelAPIReason{
		http.StatusUnauthorized: broadcast.ChannelAPIMissingScope,
	},
}

// GetFollowedChannels fetches every channel userID follows, walking Twitch's
// pagination cursor up to maxFollowedChannelPages. Duplicate logins across
// pages are dropped, so a follow list that shifts mid-walk cannot produce
// repeated picker entries. A walk the page cap, a pagination guard or a
// timeout after the first channels cuts short still returns what it read,
// marked Partial: the picker is a search box, and a partial list serves it
// better than none, as long as it does not pass for the whole list.
func (c *FollowedChannelsClient) GetFollowedChannels(ctx context.Context, userID string) (broadcast.FollowedChannelList, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return broadcast.FollowedChannelList{}, fmt.Errorf("get Twitch followed channels: missing user ID")
	}

	var followed []broadcast.FollowedChannel
	seen := make(map[string]bool)
	walk := pageWalk{
		endpoint: c.endpoint,
		query:    url.Values{"user_id": {userID}, "first": {strconv.Itoa(followedChannelsPageLimit)}},
		labels:   followedChannelsLabels,
		maxPages: maxFollowedChannelPages,
	}
	err := paginate(ctx, c.transport, walk, func(page helixFollowedChannelsResponse) bool {
		for _, item := range page.Data {
			login := strings.TrimSpace(textsafe.Display(item.BroadcasterLogin))
			if login == "" || seen[strings.ToLower(login)] {
				continue
			}
			seen[strings.ToLower(login)] = true
			followedAt, _ := time.Parse(time.RFC3339, item.FollowedAt)
			followed = append(followed, broadcast.FollowedChannel{
				BroadcasterID:    strings.TrimSpace(item.BroadcasterID),
				BroadcasterLogin: login,
				BroadcasterName:  textsafe.Display(strings.TrimSpace(item.BroadcasterName)),
				FollowedAt:       followedAt,
			})
		}
		return false
	})
	switch {
	case err == nil:
		return broadcast.FollowedChannelList{Channels: followed}, nil
	case errors.Is(err, ErrPaginationIncomplete), len(followed) > 0 && isTimeout(err):
		return broadcast.FollowedChannelList{Channels: followed, Partial: true}, nil
	default:
		return broadcast.FollowedChannelList{}, err
	}
}

// isTimeout reports whether err is a request running out of time: the
// per-attempt RequestTimeout, the HTTP client's own timeout or the caller's
// deadline (context.DeadlineExceeded is a net.Error too). A cancellation is
// the caller giving up, not a timeout.
func isTimeout(err error) bool {
	netErr, ok := errors.AsType[net.Error](err)
	return ok && netErr.Timeout()
}

type helixFollowedChannelsResponse struct {
	Total      int                        `json:"total"`
	Data       []helixFollowedChannelItem `json:"data"`
	Pagination struct {
		Cursor string `json:"cursor"`
	} `json:"pagination"`
}

func (r helixFollowedChannelsResponse) nextCursor() string {
	return strings.TrimSpace(r.Pagination.Cursor)
}

func (r helixFollowedChannelsResponse) empty() bool { return len(r.Data) == 0 }

type helixFollowedChannelItem struct {
	BroadcasterID    string `json:"broadcaster_id"`
	BroadcasterLogin string `json:"broadcaster_login"`
	BroadcasterName  string `json:"broadcaster_name"`
	FollowedAt       string `json:"followed_at"`
}
