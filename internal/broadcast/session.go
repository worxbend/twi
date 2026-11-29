package broadcast

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Metrics page sizes. Followers fetches a page large enough to spot new
// followers between polls; subscriptions needs only the totals.
const (
	metricsFollowerLimit     = 25
	metricsSubscriptionLimit = 1
)

// Ports are the Twitch lookups a Session reaches Twitch through. Any of them
// may be nil: the credentials or configuration that would enable it are
// missing, and the features built on it stay off (see Session.Has).
type Ports struct {
	Streams          StreamLookup
	Channels         ChannelManager
	Games            GameLookup
	Users            UserLookup
	Markers          MarkerManager
	Clips            ClipManager
	Followers        FollowerLookup
	Subscriptions    SubscriptionLookup
	FollowedChannels FollowedChannelLookup
}

// Self identifies the token owner, whose channel the broadcaster-scoped calls
// act on.
type Self struct {
	// Login is the token owner's Twitch login.
	Login string
	// UserID is the owner's Twitch user ID when the caller already knows it.
	// When empty, it is resolved from Login through Ports.Users on first use.
	UserID string
}

// Session is the broadcaster's view of Twitch metadata for one signed-in
// account: its own channel info, markers, clips and metrics, plus the lookups
// the UI needs around them. It resolves the account's user ID once and
// reuses it for every broadcaster-scoped call.
//
// A Session is safe for concurrent use. A nil *Session has every feature
// unavailable.
type Session struct {
	ports Ports
	login string

	mu     sync.Mutex
	selfID string
}

// NewSession returns a Session for self over ports.
func NewSession(self Self, ports Ports) *Session {
	return &Session{ports: ports, login: self.Login, selfID: self.UserID}
}

// KnownSelfID returns the token owner's user ID if it has been resolved, or
// "" without doing any lookup.
func (s *Session) KnownSelfID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selfID
}

// SelfID returns the token owner's user ID, the broadcaster_id every
// broadcaster-scoped Helix call needs. The first successful lookup is cached.
func (s *Session) SelfID(ctx context.Context) (string, error) {
	if id := s.KnownSelfID(); id != "" {
		return id, nil
	}
	id, err := s.UserID(ctx, s.selfLogin())
	if err != nil {
		return "", err
	}
	s.rememberSelfID(id)
	return id, nil
}

// UserID resolves login to its Twitch user ID. The match is
// case-insensitive, as Twitch logins are.
func (s *Session) UserID(ctx context.Context, login string) (string, error) {
	login = strings.TrimSpace(login)
	if !s.Has(FeatureUsers) || login == "" {
		return "", errors.New("resolve your Twitch user ID: missing username or user lookup")
	}
	users, err := s.ports.Users.GetUsers(ctx, UserLookupRequest{UserLogins: []string{login}})
	if err != nil {
		return "", err
	}
	for _, u := range users {
		if strings.EqualFold(u.Login, login) {
			return u.UserID, nil
		}
	}
	return "", fmt.Errorf("could not resolve a Twitch user ID for %q", login)
}

// StreamStatus reports live status for each login.
func (s *Session) StreamStatus(ctx context.Context, logins []string) ([]StreamInfo, error) {
	if !s.Has(FeatureStreamStatus) {
		return nil, UnavailableError{Feature: FeatureStreamStatus}
	}
	return s.ports.Streams.GetStreams(ctx, logins)
}

// ChannelInfo returns the token owner's channel information.
func (s *Session) ChannelInfo(ctx context.Context) (ChannelInfo, error) {
	if !s.Has(FeatureChannelInfo) {
		return ChannelInfo{}, UnavailableError{Feature: FeatureChannelInfo}
	}
	id, err := s.SelfID(ctx)
	if err != nil {
		return ChannelInfo{}, err
	}
	return s.ports.Channels.GetChannelInformation(ctx, id)
}

// UpdateChannelInfo applies update to the token owner's channel.
func (s *Session) UpdateChannelInfo(ctx context.Context, update ChannelInfoUpdate) error {
	if !s.Has(FeatureChannelInfo) {
		return UnavailableError{Feature: FeatureChannelInfo}
	}
	id, err := s.SelfID(ctx)
	if err != nil {
		return err
	}
	return s.ports.Channels.ModifyChannelInformation(ctx, id, update)
}

// SearchCategories returns at most limit categories matching query.
func (s *Session) SearchCategories(ctx context.Context, query string, limit int) ([]Game, error) {
	if !s.Has(FeatureCategories) {
		return nil, UnavailableError{Feature: FeatureCategories}
	}
	return s.ports.Games.SearchCategories(ctx, query, limit)
}

// Markers lists the token owner's stream markers; limit 0 lets the adapter
// choose.
func (s *Session) Markers(ctx context.Context, limit int) ([]StreamMarker, error) {
	if !s.Has(FeatureMarkers) {
		return nil, UnavailableError{Feature: FeatureMarkers}
	}
	id, err := s.SelfID(ctx)
	if err != nil {
		return nil, err
	}
	return s.ports.Markers.GetStreamMarkers(ctx, id, limit)
}

// CreateMarker marks the current moment of the token owner's live stream.
func (s *Session) CreateMarker(ctx context.Context, description string) (StreamMarker, error) {
	if !s.Has(FeatureMarkers) {
		return StreamMarker{}, UnavailableError{Feature: FeatureMarkers}
	}
	id, err := s.SelfID(ctx)
	if err != nil {
		return StreamMarker{}, err
	}
	return s.ports.Markers.CreateStreamMarker(ctx, id, description)
}

// FollowedChannels lists the channels the token owner follows.
func (s *Session) FollowedChannels(ctx context.Context) (FollowedChannelList, error) {
	if !s.Has(FeatureFollowedChannels) {
		return FollowedChannelList{}, UnavailableError{Feature: FeatureFollowedChannels}
	}
	id, err := s.SelfID(ctx)
	if err != nil {
		return FollowedChannelList{}, err
	}
	return s.ports.FollowedChannels.GetFollowedChannels(ctx, id)
}

func (s *Session) selfLogin() string {
	if s == nil {
		return ""
	}
	return s.login
}

func (s *Session) rememberSelfID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selfID = id
}

// isSelf reports whether login names the token owner.
func (s *Session) isSelf(login string) bool {
	return strings.EqualFold(login, s.selfLogin())
}
