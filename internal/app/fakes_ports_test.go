package app

import (
	"context"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

// useBroadcast gives m a broadcast session over ports that acts for m's
// configured login. A non-empty selfID counts as already resolved, as if an
// earlier Helix call had looked it up.
func useBroadcast(m *shellModel, selfID string, ports broadcast.Ports) {
	m.services.broadcast = broadcast.NewSession(broadcast.Self{Login: m.settings.identity.Login, UserID: selfID}, ports)
}

type appFakeChannelManager struct {
	info       broadcast.ChannelInfo
	getErr     error
	modifyErr  error
	lastUpdate broadcast.ChannelInfoUpdate
	modified   bool
}

func (f *appFakeChannelManager) GetChannelInformation(context.Context, string) (broadcast.ChannelInfo, error) {
	return f.info, f.getErr
}

func (f *appFakeChannelManager) ModifyChannelInformation(_ context.Context, _ string, update broadcast.ChannelInfoUpdate) error {
	f.modified = true
	f.lastUpdate = update
	return f.modifyErr
}

type appFakeGameLookup struct {
	games map[string]broadcast.Game
	err   error
}

func (f *appFakeGameLookup) SearchCategories(_ context.Context, query string, limit int) ([]broadcast.Game, error) {
	if f.err != nil {
		return nil, f.err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var matches []broadcast.Game
	for name, game := range f.games {
		if query == "" || strings.Contains(strings.ToLower(name), query) {
			matches = append(matches, game)
		}
	}
	slices.SortFunc(matches, func(a, b broadcast.Game) int { return strings.Compare(a.Name, b.Name) })
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

type appFakeUserLookup struct {
	users []broadcast.UserIdentity
	err   error
}

func (f *appFakeUserLookup) GetUsers(context.Context, broadcast.UserLookupRequest) ([]broadcast.UserIdentity, error) {
	return f.users, f.err
}

type appFakeFollowerLookup struct {
	page broadcast.FollowersPage
	err  error
}

func (f *appFakeFollowerLookup) GetChannelFollowers(context.Context, string, int) (broadcast.FollowersPage, error) {
	return f.page, f.err
}

type appFakeSubscriptionLookup struct {
	page broadcast.SubscriptionsPage
	err  error
}

func (f *appFakeSubscriptionLookup) GetBroadcasterSubscriptions(context.Context, string, int) (broadcast.SubscriptionsPage, error) {
	return f.page, f.err
}

type appFakeClipManager struct {
	clip   broadcast.Clip
	err    error
	calls  int
	lastID string
}

func (f *appFakeClipManager) CreateClip(_ context.Context, broadcasterID string) (broadcast.Clip, error) {
	f.calls++
	f.lastID = broadcasterID
	return f.clip, f.err
}

type appFakeMarkerManager struct {
	markers   []broadcast.StreamMarker
	getErr    error
	created   broadcast.StreamMarker
	createErr error

	lastCreateDescription string
	createCalls           int
}

func (f *appFakeMarkerManager) GetStreamMarkers(context.Context, string, int) ([]broadcast.StreamMarker, error) {
	return f.markers, f.getErr
}

func (f *appFakeMarkerManager) CreateStreamMarker(_ context.Context, _ string, description string) (broadcast.StreamMarker, error) {
	f.createCalls++
	f.lastCreateDescription = description
	return f.created, f.createErr
}

type fakeEmoteListerForApp struct {
	global  []twitch.EmoteMetadata
	channel map[string][]twitch.EmoteMetadata
}

func (f *fakeEmoteListerForApp) GetGlobalEmotes(context.Context) ([]twitch.EmoteMetadata, error) {
	return f.global, nil
}

func (f *fakeEmoteListerForApp) GetChannelEmotes(_ context.Context, channelID string) ([]twitch.EmoteMetadata, error) {
	return f.channel[channelID], nil
}

type appFakeSystemNotifier struct {
	notifications []SystemNotification
	err           error
}

func (n *appFakeSystemNotifier) Notify(ctx context.Context, notification SystemNotification) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	n.notifications = append(n.notifications, notification)
	return n.err
}
