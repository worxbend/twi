package helix

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/textsafe"
)

const (
	defaultStreamMarkerListLimit = 20
	maxStreamMarkerListLimit     = 100
)

// MarkersClient creates and lists stream markers through Twitch Helix
// "Create/Get Stream Markers".
type MarkersClient struct {
	endpoint string
	transport
}

var _ broadcast.MarkerManager = (*MarkersClient)(nil)

// NewMarkersClient creates a MarkerManager backed by Twitch Helix HTTP.
// The returned client performs no network I/O until a method is called.
func NewMarkersClient(cfg ClientConfig) *MarkersClient {
	return &MarkersClient{
		endpoint:  endpointOrDefault(cfg.Endpoint, defaultHelixStreamMarkersURL),
		transport: newTransport(cfg),
	}
}

// CreateStreamMarker marks the current moment in userID's active stream.
// Twitch rejects this (with a 400) when the broadcaster is not currently
// live; description is optional and truncated by Twitch at 140 characters.
func (c *MarkersClient) CreateStreamMarker(ctx context.Context, userID, description string) (broadcast.StreamMarker, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return broadcast.StreamMarker{}, fmt.Errorf("create Twitch stream marker: missing broadcaster ID")
	}
	if err := ctx.Err(); err != nil {
		return broadcast.StreamMarker{}, err
	}

	decoded, err := sendJSON[helixCreateMarkerResponse](ctx, c.transport,
		writeRequest{method: http.MethodPost, endpoint: c.endpoint, body: helixCreateMarkerRequest{UserID: userID, Description: strings.TrimSpace(description)}},
		writeLabels{
			encodeAction: "encode Twitch stream marker request",
			createAction: "create Twitch stream marker request",
			decodeAction: "decode Twitch stream marker response",
			errorLabels:  markerErrorLabels("create Twitch stream marker", "Create Stream Marker"),
		})
	if err != nil {
		return broadcast.StreamMarker{}, err
	}
	if len(decoded.Data) == 0 {
		return broadcast.StreamMarker{}, fmt.Errorf("create Twitch stream marker: empty response")
	}
	return toStreamMarker(decoded.Data[0]), nil
}

// GetStreamMarkers lists markers for userID's most recent video (the
// current live broadcast's in-progress VOD, when live), most recent video
// first, in the order Twitch created the markers.
func (c *MarkersClient) GetStreamMarkers(ctx context.Context, userID string, limit int) ([]broadcast.StreamMarker, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, fmt.Errorf("get Twitch stream markers: missing broadcaster ID")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	limit = clampLimit(limit, defaultStreamMarkerListLimit, maxStreamMarkerListLimit)

	endpoint, err := queryURL(c.endpoint, url.Values{
		"user_id": {userID},
		"first":   {strconv.Itoa(limit)},
	})
	if err != nil {
		return nil, credentialSafeUserError("create Twitch stream markers request", err, c.token())
	}

	decoded, err := getJSON[helixStreamMarkersListResponse](ctx, c.transport, endpoint,
		markerErrorLabels("get Twitch stream markers", "Get Stream Markers"))
	if err != nil {
		return nil, err
	}
	if len(decoded.Data) == 0 || len(decoded.Data[0].Videos) == 0 {
		return nil, nil
	}
	videoMarkers := decoded.Data[0].Videos[0].Markers
	out := make([]broadcast.StreamMarker, 0, len(videoMarkers))
	for _, m := range videoMarkers {
		out = append(out, toStreamMarker(m))
	}
	return out, nil
}

// markerErrorLabels describes a failure from this adapter's Helix calls. Twitch
// answers 401 for a token that is expired or missing the required scope and
// 404 for a broadcaster that is not live; callers tell those apart to explain
// the failure, so both arrive wrapped in a ChannelAPIError.
func markerErrorLabels(action, endpoint string) errorLabels {
	return errorLabels{
		action:   action,
		subject:  "stream markers",
		endpoint: endpoint,
		channelAPIReasons: map[int]broadcast.ChannelAPIReason{
			http.StatusUnauthorized: broadcast.ChannelAPIMissingScope,
			http.StatusNotFound:     broadcast.ChannelAPINoVideoFound,
		},
	}
}

func toStreamMarker(m helixMarker) broadcast.StreamMarker {
	createdAt, _ := time.Parse(time.RFC3339, m.CreatedAt)
	return broadcast.StreamMarker{
		ID:              strings.TrimSpace(m.ID),
		CreatedAt:       createdAt,
		Description:     textsafe.Display(m.Description),
		PositionSeconds: m.PositionSeconds,
		URL:             strings.TrimSpace(textsafe.Display(m.URL)),
	}
}

type helixCreateMarkerRequest struct {
	UserID      string `json:"user_id"`
	Description string `json:"description,omitempty"`
}

type helixCreateMarkerResponse struct {
	Data []helixMarker `json:"data"`
}

type helixMarker struct {
	ID              string `json:"id"`
	CreatedAt       string `json:"created_at"`
	Description     string `json:"description"`
	PositionSeconds int    `json:"position_seconds"`
	URL             string `json:"URL"`
}

type helixStreamMarkersListResponse struct {
	Data []helixStreamMarkersUser `json:"data"`
}

type helixStreamMarkersUser struct {
	UserID   string                    `json:"user_id"`
	UserName string                    `json:"user_name"`
	Videos   []helixStreamMarkersVideo `json:"videos"`
}

type helixStreamMarkersVideo struct {
	VideoID string        `json:"video_id"`
	Markers []helixMarker `json:"markers"`
}
