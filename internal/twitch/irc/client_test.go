package irc

import (
	"context"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/chatservice"
)

// chatservice runs Client as its Reader. ADR 0011 forbids production irc code
// from importing chatservice, so the compile-time check lives in a test file:
// go vet and go test fail if Client stops satisfying the interface.
var _ chatservice.Reader = (*Client)(nil)

func TestNewIRCClientValidatesRequiredConfigWithoutLeakingToken(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "username",
			cfg: Config{ReservePermit: func(context.Context, string, string) error { return nil },
				OAuthToken: "oauth:secret-token",
				Channels:   []string{"example"},
			},
			want: "username",
		},
		{
			name: "token",
			cfg: Config{ReservePermit: func(context.Context, string, string) error { return nil },
				Username: "viewer",
				Channels: []string{"example"},
			},
			want: "OAuth token",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewClient(tt.cfg)
			if err == nil {
				t.Fatal("NewClient returned nil error, want validation error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to mention %q", err.Error(), tt.want)
			}
			if strings.Contains(err.Error(), "oauth:secret-token") {
				t.Fatalf("error leaked token: %q", err.Error())
			}
		})
	}
}

// Starting with no channel is supported: `twi chat` without
// --channel/--channels connects and waits for the /channels picker to join
// the first one.
func TestNewIRCClientAllowsNoChannels(t *testing.T) {
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:secret-token",
	})
	if err != nil {
		t.Fatalf("NewClient error = %v, want nil for a channel-less start", err)
	}
	if len(client.channels) != 0 {
		t.Fatalf("channels = %#v, want none", client.channels)
	}
}

func TestNewIRCClientNormalizesChannelsAndCapabilities(t *testing.T) {
	client, err := NewClient(Config{ReservePermit: func(context.Context, string, string) error { return nil },
		Username:   "viewer",
		OAuthToken: "oauth:secret-token",
		Channels:   []string{"#Example", " second "},
	})
	if err != nil {
		t.Fatalf("NewClient returned error: %v", err)
	}
	if got, want := client.channels, []string{"example", "second"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("channels = %#v, want %#v", got, want)
	}
}
