package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

const maxModeratedChannelPages = 50

// ErrModeratorProofIncomplete reports a moderated-channel walk that stopped
// before it could prove or rule out every selected ID. It wraps
// ErrPaginationIncomplete.
var ErrModeratorProofIncomplete error = moderatorProofIncomplete{}

type moderatorProofIncomplete struct{}

func (moderatorProofIncomplete) Error() string {
	return "moderated channel lookup exceeded pagination bound"
}

func (moderatorProofIncomplete) Unwrap() error { return ErrPaginationIncomplete }

// moderatedChannelsLabels reports every Get Moderated Channels failure. A
// 401 means the token lacks user:read:moderated_channels.
var moderatedChannelsLabels = errorLabels{
	action:   "get Twitch moderated channels",
	subject:  "moderated channels",
	endpoint: "Get Moderated Channels",

	channelAPIReasons: map[int]broadcast.ChannelAPIReason{
		http.StatusUnauthorized: broadcast.ChannelAPIMissingScope,
	},
}

type ModeratedChannelsClient struct {
	transport
	endpoint string
}

var _ broadcast.ModeratedChannelLookup = (*ModeratedChannelsClient)(nil)

func NewModeratedChannelsClient(config ClientConfig) *ModeratedChannelsClient {
	return &ModeratedChannelsClient{transport: newTransport(config), endpoint: endpointOrDefault(config.Endpoint, defaultHelixModeratedChannelsURL)}
}

// GetModeratedChannels proves positive selected IDs from current Twitch results.
// Pagination is bounded by 50 pages and the caller's context. If all selected
// IDs are found, no further pages are needed. An incomplete negative lookup is
// returned as an error, never mistaken for an authoritative complete list.
func (c *ModeratedChannelsClient) GetModeratedChannels(ctx context.Context, userID string, selected []string) ([]broadcast.ModeratedChannel, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, errors.New("moderated channel lookup requires token user ID")
	}
	if len(selected) == 0 || len(selected) > twitch.MaxJoinedChannels {
		return nil, fmt.Errorf("moderated channel lookup requires 1 to %d selected IDs", twitch.MaxJoinedChannels)
	}
	wanted := map[string]bool{}
	for _, id := range selected {
		if strings.TrimSpace(id) == "" {
			return nil, errors.New("moderated channel lookup requires nonempty broadcaster IDs")
		}
		wanted[id] = true
	}
	result := []broadcast.ModeratedChannel{}
	seenIDs := map[string]bool{}
	walk := pageWalk{
		endpoint: c.endpoint,
		query:    url.Values{"user_id": {userID}, "first": {"100"}},
		labels:   moderatedChannelsLabels,
		maxPages: maxModeratedChannelPages,
	}
	err := paginate(ctx, c.transport, walk, func(page moderatedChannelsResponse) bool {
		for _, item := range page.Data {
			if wanted[item.BroadcasterID] && !seenIDs[item.BroadcasterID] {
				seenIDs[item.BroadcasterID] = true
				result = append(result, broadcast.ModeratedChannel{BroadcasterID: item.BroadcasterID, BroadcasterLogin: twitch.ChannelKey(item.BroadcasterLogin), BroadcasterName: textsafe.Display(item.BroadcasterName)})
			}
		}
		return len(seenIDs) == len(wanted)
	})
	if errors.Is(err, ErrPaginationIncomplete) {
		return nil, ErrModeratorProofIncomplete
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r moderatedChannelsResponse) nextCursor() string { return r.Pagination.Cursor }

func (r moderatedChannelsResponse) empty() bool { return len(r.Data) == 0 }

type moderatedChannelsResponse struct {
	Data []struct {
		BroadcasterID    string `json:"broadcaster_id"`
		BroadcasterLogin string `json:"broadcaster_login"`
		BroadcasterName  string `json:"broadcaster_name"`
	} `json:"data"`
	Pagination struct {
		Cursor string `json:"cursor"`
	} `json:"pagination"`
}
