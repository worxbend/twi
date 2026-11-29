// Package broadcasttest provides scripted fakes of the broadcast ports. Only
// tests import it.
package broadcasttest

import (
	"context"
	"sync"

	"github.com/worxbend/twi/internal/broadcast"
)

// Users answers every lookup with Identities, or Err. Safe for concurrent
// use; Calls counts the lookups.
type Users struct {
	Identities []broadcast.UserIdentity
	Err        error

	mu    sync.Mutex
	calls int
}

func (u *Users) GetUsers(context.Context, broadcast.UserLookupRequest) ([]broadcast.UserIdentity, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	return u.Identities, u.Err
}

// Calls reports how many lookups ran.
func (u *Users) Calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}

// Channels answers Get with Info or GetErr and records the last broadcaster
// ID and update.
type Channels struct {
	Info       broadcast.ChannelInfo
	GetErr     error
	ModifyErr  error
	LastID     string
	LastUpdate broadcast.ChannelInfoUpdate
}

func (c *Channels) GetChannelInformation(_ context.Context, id string) (broadcast.ChannelInfo, error) {
	c.LastID = id
	return c.Info, c.GetErr
}

func (c *Channels) ModifyChannelInformation(_ context.Context, id string, update broadcast.ChannelInfoUpdate) error {
	c.LastID, c.LastUpdate = id, update
	return c.ModifyErr
}

// Markers answers with List or Created and records the last broadcaster ID.
type Markers struct {
	List      []broadcast.StreamMarker
	Created   broadcast.StreamMarker
	Err       error
	LastID    string
	LastLimit int
}

func (m *Markers) GetStreamMarkers(_ context.Context, id string, limit int) ([]broadcast.StreamMarker, error) {
	m.LastID, m.LastLimit = id, limit
	return m.List, m.Err
}

func (m *Markers) CreateStreamMarker(_ context.Context, id, description string) (broadcast.StreamMarker, error) {
	m.LastID = id
	created := m.Created
	created.Description = description
	return created, m.Err
}

// Clips answers with Clip or Err and records the last broadcaster ID.
type Clips struct {
	Clip   broadcast.Clip
	Err    error
	LastID string
}

func (c *Clips) CreateClip(_ context.Context, id string) (broadcast.Clip, error) {
	c.LastID = id
	return c.Clip, c.Err
}

// Followers answers with Page or Err and records the last call.
type Followers struct {
	Page      broadcast.FollowersPage
	Err       error
	LastID    string
	LastLimit int
}

func (f *Followers) GetChannelFollowers(_ context.Context, id string, limit int) (broadcast.FollowersPage, error) {
	f.LastID, f.LastLimit = id, limit
	return f.Page, f.Err
}

// Subscriptions answers with Page or Err and records the last call.
type Subscriptions struct {
	Page      broadcast.SubscriptionsPage
	Err       error
	LastID    string
	LastLimit int
}

func (s *Subscriptions) GetBroadcasterSubscriptions(_ context.Context, id string, limit int) (broadcast.SubscriptionsPage, error) {
	s.LastID, s.LastLimit = id, limit
	return s.Page, s.Err
}

// FollowedChannels answers with List (marked Partial) or Err and records the
// last user ID.
type FollowedChannels struct {
	List    []broadcast.FollowedChannel
	Partial bool
	Err     error
	LastID  string
}

func (f *FollowedChannels) GetFollowedChannels(_ context.Context, id string) (broadcast.FollowedChannelList, error) {
	f.LastID = id
	return broadcast.FollowedChannelList{Channels: f.List, Partial: f.Partial}, f.Err
}
