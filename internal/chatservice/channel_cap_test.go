package chatservice

import (
	"context"
	"fmt"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// TestNewChannelSelectionKeepsItsRules pins how New validates the selection
// (NET-017, ARCH-017): the 100-channel cap and its wording, the invalid-login
// wording, and duplicate removal in input order.
func TestNewChannelSelectionKeepsItsRules(t *testing.T) {
	factory := func(context.Context) (Reader, error) { return &fakeClient{}, nil }
	names := make([]string, 101)
	for i := range names {
		names[i] = fmt.Sprintf("channel%d", i)
	}
	many := twitchtest.MustChannels(names...)
	const capText = "chat reader requires 1 to 100 channels"
	for _, tt := range []struct {
		name     string
		channels []twitch.Channel
		want     string
	}{
		{name: "empty", channels: nil, want: capText},
		{name: "over the cap", channels: many, want: capText},
		{name: "invalid login", channels: []twitch.Channel{{}}, want: "invalid channel login"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(Config{Factory: factory, Channels: tt.channels}); err == nil || err.Error() != tt.want {
				t.Fatalf("New error = %v, want %q", err, tt.want)
			}
		})
	}
	service, err := New(Config{Factory: factory, Channels: many[:100]})
	if err != nil || len(service.SelectedChannels()) != 100 {
		t.Fatalf("100 channels rejected: %v", err)
	}
	service, err = New(Config{Factory: factory, Channels: twitchtest.MustChannels("beta", "alpha", "beta")})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(service.SelectedChannels()); got != "[beta alpha]" {
		t.Fatalf("selection = %v, want duplicates removed in input order", got)
	}
}
