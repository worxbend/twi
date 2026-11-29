package broadcast_test

import (
	"context"
	"errors"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/broadcast/broadcasttest"
)

func TestCreateClipOfAnotherChannelLeavesSelfAlone(t *testing.T) {
	users := &broadcasttest.Users{Identities: []broadcast.UserIdentity{{UserID: "456", Login: "example"}}}
	clips := &broadcasttest.Clips{Clip: broadcast.Clip{ID: "c1"}}
	session := broadcast.NewSession(broadcast.Self{Login: "streamer", UserID: "123"}, broadcast.Ports{Users: users, Clips: clips})

	result, err := session.CreateClip(context.Background(), broadcast.ClipTarget{Login: "example"})
	if err != nil || result.BroadcasterID != "456" || result.Clip.ID != "c1" || clips.LastID != "456" {
		t.Fatalf("CreateClip() = %+v, %v (clipped %q)", result, err, clips.LastID)
	}
	if got := session.KnownSelfID(); got != "123" {
		t.Fatalf("KnownSelfID() = %q, want unchanged 123", got)
	}
}

func TestCreateClipOfOwnChannelFillsSelfID(t *testing.T) {
	tests := []struct {
		name   string
		target broadcast.ClipTarget
		users  *broadcasttest.Users
	}{
		{"resolved", broadcast.ClipTarget{Login: "STREAMER"}, streamerUsers()},
		{"known", broadcast.ClipTarget{Login: "streamer", ID: "123"}, &broadcasttest.Users{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clips := &broadcasttest.Clips{}
			session := broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{Users: tt.users, Clips: clips})

			if _, err := session.CreateClip(context.Background(), tt.target); err != nil || clips.LastID != "123" {
				t.Fatalf("CreateClip() error = %v (clipped %q)", err, clips.LastID)
			}
			if got := session.KnownSelfID(); got != "123" {
				t.Fatalf("KnownSelfID() = %q, want 123", got)
			}
		})
	}
}

func TestCreateClipFailureKeepsBroadcasterID(t *testing.T) {
	clips := &broadcasttest.Clips{Err: errors.New("not live")}
	session := broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{Clips: clips})

	result, err := session.CreateClip(context.Background(), broadcast.ClipTarget{Login: "example", ID: "456"})
	if err == nil || result.BroadcasterID != "456" {
		t.Fatalf("CreateClip() = %+v, %v; want the ID kept with the error", result, err)
	}
}

func TestMetricsReportsEachHalf(t *testing.T) {
	followers := &broadcasttest.Followers{Page: broadcast.FollowersPage{Total: 42}}
	subs := &broadcasttest.Subscriptions{Err: errors.New("twitch says no")}
	session := broadcast.NewSession(broadcast.Self{Login: "streamer", UserID: "123"},
		broadcast.Ports{Followers: followers, Subscriptions: subs})

	metrics, err := session.Metrics(context.Background())
	if err != nil {
		t.Fatalf("Metrics() error = %v", err)
	}
	if metrics.Followers.Total != 42 || metrics.FollowersErr != nil || followers.LastID != "123" || followers.LastLimit != 25 {
		t.Fatalf("followers = %+v, %v (id %q, limit %d)", metrics.Followers, metrics.FollowersErr, followers.LastID, followers.LastLimit)
	}
	if metrics.SubscriptionsErr == nil || subs.LastID != "123" || subs.LastLimit != 1 {
		t.Fatalf("subscriptions err = %v (id %q, limit %d)", metrics.SubscriptionsErr, subs.LastID, subs.LastLimit)
	}
}

func TestMetricsWithOneLookupMarksTheOtherUnavailable(t *testing.T) {
	session := broadcast.NewSession(broadcast.Self{Login: "streamer", UserID: "123"},
		broadcast.Ports{Followers: &broadcasttest.Followers{}})

	metrics, err := session.Metrics(context.Background())
	var unavailable broadcast.UnavailableError
	if err != nil || metrics.FollowersErr != nil || !errors.As(metrics.SubscriptionsErr, &unavailable) {
		t.Fatalf("Metrics() = %+v, %v; want followers ok and subscriptions unavailable", metrics, err)
	}
}

func TestMetricsResolveFailure(t *testing.T) {
	session := broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{Followers: &broadcasttest.Followers{}})

	if _, err := session.Metrics(context.Background()); err == nil {
		t.Fatal("Metrics() error = nil, want the self-ID resolution error")
	}
}
