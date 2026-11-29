package broadcast_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/broadcast/broadcasttest"
)

func streamerUsers() *broadcasttest.Users {
	return &broadcasttest.Users{Identities: []broadcast.UserIdentity{{UserID: "123", Login: "Streamer"}}}
}

func TestSelfIDResolvesOnceAndCaches(t *testing.T) {
	users := streamerUsers()
	session := broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{Users: users})

	for range 2 {
		id, err := session.SelfID(context.Background())
		if err != nil || id != "123" {
			t.Fatalf("SelfID() = %q, %v; want 123, nil", id, err)
		}
	}
	if users.Calls() != 1 {
		t.Fatalf("user lookups = %d, want 1 (cached after the first)", users.Calls())
	}
	if got := session.KnownSelfID(); got != "123" {
		t.Fatalf("KnownSelfID() = %q, want 123", got)
	}
}

func TestSelfIDKnownUpFrontSkipsLookup(t *testing.T) {
	users := streamerUsers()
	session := broadcast.NewSession(broadcast.Self{Login: "streamer", UserID: "999"}, broadcast.Ports{Users: users})

	if id, err := session.SelfID(context.Background()); err != nil || id != "999" {
		t.Fatalf("SelfID() = %q, %v; want 999, nil", id, err)
	}
	if users.Calls() != 0 {
		t.Fatalf("user lookups = %d, want 0", users.Calls())
	}
}

func TestSelfIDErrorTexts(t *testing.T) {
	tests := []struct {
		name    string
		session *broadcast.Session
		want    string
	}{
		{"nil session", nil, "resolve your Twitch user ID: missing username or user lookup"},
		{"no user lookup", broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{}),
			"resolve your Twitch user ID: missing username or user lookup"},
		{"no login", broadcast.NewSession(broadcast.Self{Login: "  "}, broadcast.Ports{Users: streamerUsers()}),
			"resolve your Twitch user ID: missing username or user lookup"},
		{"unknown login", broadcast.NewSession(broadcast.Self{Login: "someone"}, broadcast.Ports{Users: streamerUsers()}),
			`could not resolve a Twitch user ID for "someone"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.session.SelfID(context.Background())
			if err == nil || err.Error() != tt.want {
				t.Fatalf("SelfID() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestSelfIDLookupErrorIsNotCached(t *testing.T) {
	users := &broadcasttest.Users{Err: errors.New("twitch says no")}
	session := broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{Users: users})

	if _, err := session.SelfID(context.Background()); err == nil {
		t.Fatal("SelfID() error = nil, want the lookup error")
	}
	users.Err, users.Identities = nil, streamerUsers().Identities
	if id, err := session.SelfID(context.Background()); err != nil || id != "123" {
		t.Fatalf("SelfID() after recovery = %q, %v; want 123, nil", id, err)
	}
}

func TestSelfIDConcurrentCallersAgree(t *testing.T) {
	session := broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{Users: streamerUsers()})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if id, err := session.SelfID(context.Background()); err != nil || id != "123" {
				t.Errorf("SelfID() = %q, %v; want 123, nil", id, err)
			}
		})
	}
	wg.Wait()
}

func TestBroadcasterCallsUseSelfID(t *testing.T) {
	channels := &broadcasttest.Channels{Info: broadcast.ChannelInfo{Title: "hello"}}
	markers := &broadcasttest.Markers{List: []broadcast.StreamMarker{{ID: "m1"}}}
	followed := &broadcasttest.FollowedChannels{List: []broadcast.FollowedChannel{{BroadcasterLogin: "friend"}}}
	session := broadcast.NewSession(broadcast.Self{Login: "streamer", UserID: "123"},
		broadcast.Ports{Channels: channels, Markers: markers, FollowedChannels: followed})
	ctx := context.Background()

	if info, err := session.ChannelInfo(ctx); err != nil || info.Title != "hello" || channels.LastID != "123" {
		t.Fatalf("ChannelInfo() = %+v, %v (id %q)", info, err, channels.LastID)
	}
	title := "new"
	if err := session.UpdateChannelInfo(ctx, broadcast.ChannelInfoUpdate{Title: &title}); err != nil ||
		channels.LastID != "123" || *channels.LastUpdate.Title != "new" {
		t.Fatalf("UpdateChannelInfo() = %v (id %q, update %+v)", err, channels.LastID, channels.LastUpdate)
	}
	if list, err := session.Markers(ctx, 0); err != nil || len(list) != 1 || markers.LastID != "123" {
		t.Fatalf("Markers() = %+v, %v (id %q)", list, err, markers.LastID)
	}
	if marker, err := session.CreateMarker(ctx, "here"); err != nil || marker.Description != "here" || markers.LastID != "123" {
		t.Fatalf("CreateMarker() = %+v, %v (id %q)", marker, err, markers.LastID)
	}
	if list, err := session.FollowedChannels(ctx); err != nil || len(list.Channels) != 1 || followed.LastID != "123" {
		t.Fatalf("FollowedChannels() = %+v, %v (id %q)", list, err, followed.LastID)
	}
}

func TestUnavailableFeatures(t *testing.T) {
	ctx := context.Background()
	for _, session := range []*broadcast.Session{nil, broadcast.NewSession(broadcast.Self{Login: "streamer"}, broadcast.Ports{})} {
		if session.Has(broadcast.FeatureChannelInfo) {
			t.Fatal("Has(FeatureChannelInfo) = true without a channel port")
		}
		_, err := session.ChannelInfo(ctx)
		var unavailable broadcast.UnavailableError
		if !errors.As(err, &unavailable) || unavailable.Feature != broadcast.FeatureChannelInfo {
			t.Fatalf("ChannelInfo() error = %v, want UnavailableError for stream info", err)
		}
		if _, err := session.CreateClip(ctx, broadcast.ClipTarget{Login: "streamer"}); !errors.As(err, &unavailable) {
			t.Fatalf("CreateClip() error = %v, want UnavailableError", err)
		}
		if _, err := session.Metrics(ctx); !errors.As(err, &unavailable) {
			t.Fatalf("Metrics() error = %v, want UnavailableError", err)
		}
	}
}

func TestUnavailableErrorNamesFeature(t *testing.T) {
	got := broadcast.UnavailableError{Feature: broadcast.FeatureClips}.Error()
	if want := "clips: unavailable (requires Twitch API credentials; run `twi login`)"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}
