package app

import (
	"context"
	"sort"
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

type appFakeChannelManager struct {
	info       twitch.ChannelInfo
	getErr     error
	modifyErr  error
	lastUpdate twitch.ChannelInfoUpdate
	modified   bool
}

func (f *appFakeChannelManager) GetChannelInformation(context.Context, string) (twitch.ChannelInfo, error) {
	return f.info, f.getErr
}

func (f *appFakeChannelManager) ModifyChannelInformation(_ context.Context, _ string, update twitch.ChannelInfoUpdate) error {
	f.modified = true
	f.lastUpdate = update
	return f.modifyErr
}

type appFakeGameLookup struct {
	games map[string]twitch.Game
	err   error
}

func (f *appFakeGameLookup) SearchCategories(_ context.Context, query string, limit int) ([]twitch.Game, error) {
	if f.err != nil {
		return nil, f.err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	var matches []twitch.Game
	for name, game := range f.games {
		if query == "" || strings.Contains(strings.ToLower(name), query) {
			matches = append(matches, game)
		}
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].Name < matches[j].Name })
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

type appFakeUserLookup struct {
	users []twitch.UserIdentity
	err   error
}

func (f *appFakeUserLookup) GetUsers(context.Context, twitch.UserLookupRequest) ([]twitch.UserIdentity, error) {
	return f.users, f.err
}

type appFakeFollowerLookup struct {
	page twitch.FollowersPage
	err  error
}

func (f *appFakeFollowerLookup) GetChannelFollowers(context.Context, string, int) (twitch.FollowersPage, error) {
	return f.page, f.err
}

type appFakeSubscriptionLookup struct {
	page twitch.SubscriptionsPage
	err  error
}

func (f *appFakeSubscriptionLookup) GetBroadcasterSubscriptions(context.Context, string, int) (twitch.SubscriptionsPage, error) {
	return f.page, f.err
}

type appFakeClipManager struct {
	clip   twitch.Clip
	err    error
	calls  int
	lastID string
}

func (f *appFakeClipManager) CreateClip(_ context.Context, broadcasterID string) (twitch.Clip, error) {
	f.calls++
	f.lastID = broadcasterID
	return f.clip, f.err
}

type appFakeMarkerManager struct {
	markers   []twitch.StreamMarker
	getErr    error
	created   twitch.StreamMarker
	createErr error

	lastCreateDescription string
	createCalls           int
}

func (f *appFakeMarkerManager) GetStreamMarkers(context.Context, string, int) ([]twitch.StreamMarker, error) {
	return f.markers, f.getErr
}

func (f *appFakeMarkerManager) CreateStreamMarker(_ context.Context, _ string, description string) (twitch.StreamMarker, error) {
	f.createCalls++
	f.lastCreateDescription = description
	return f.created, f.createErr
}

type fakeEmoteListerForApp struct {
	global []twitch.EmoteMetadata
}

func (f *fakeEmoteListerForApp) GetGlobalEmotes(context.Context) ([]twitch.EmoteMetadata, error) {
	return f.global, nil
}

func (f *fakeEmoteListerForApp) GetChannelEmotes(context.Context, string) ([]twitch.EmoteMetadata, error) {
	return nil, nil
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
