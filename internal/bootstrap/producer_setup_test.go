package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// newProducerDelivery builds its runtimeauth manager against real Twitch.
// These cases pin the paths that fail before any network call; transport
// selection is tested through the newUserProducerDelivery seam
// (producer_test.go).

func TestNewProducerDeliveryRejectsMissingTokenBeforeNetwork(t *testing.T) {
	t.Parallel()
	for _, transport := range []automation.Transport{automation.TransportHelix, automation.TransportIRC} {
		t.Run(string(transport), func(t *testing.T) {
			cfg := config.Default()
			settings := cli.DeliverySettings{Transport: transport, ConnectTimeout: time.Second, RequestTimeout: time.Second}

			delivery, err := testState(t).newProducerDelivery(context.Background(), cfg, credentials.Resolution{}, settings)

			if delivery != nil || !errors.Is(err, twitch.ErrAuthFailed) || !strings.Contains(err.Error(), "OAuth token invalid") {
				t.Fatalf("newProducerDelivery = %v, %v; want nil and an invalid-token auth failure", delivery, err)
			}
		})
	}
}

// App mode goes to newAppProducerDelivery, which stops at the app-token step
// before any request is sent when credentials or the setup deadline are
// missing.
func TestNewProducerDeliveryAppModeStopsBeforeNetwork(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		clientID, secret   string
		connectTimeout     time.Duration
		wantErr            error
		wantDetailFragment string
	}{
		{name: "missing app credentials", connectTimeout: time.Second, wantErr: twitch.ErrAuthFailed, wantDetailFragment: "requires client ID and client secret"},
		// A caller whose deadline has passed starts no shared app token
		// grant and reports its own deadline.
		{name: "expired setup deadline", clientID: "client", secret: "secret", connectTimeout: 0, wantErr: context.DeadlineExceeded, wantDetailFragment: "deadline exceeded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Twitch.ClientID, cfg.Twitch.ClientSecret = tt.clientID, secret.NewSecret(tt.secret)
			settings := cli.DeliverySettings{Auth: "app", SenderLogin: "bot", ConnectTimeout: tt.connectTimeout, RequestTimeout: time.Second}

			delivery, err := testState(t).newProducerDelivery(context.Background(), cfg, credentials.Resolution{}, settings)

			if delivery != nil || err == nil {
				t.Fatalf("newProducerDelivery(app) = %v, %v; want nil and an error", delivery, err)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want it to wrap %v", err, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantDetailFragment) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantDetailFragment)
			}
		})
	}
}

// produceOver runs `twi produce` through cli with a fake token over a
// delivery that sends through send.
func produceOver(t *testing.T, authorization producer.Authorization, send sendFunc, args ...string) cliResult {
	t.Helper()
	environ := privateEnviron(t, "TWI_TWITCH_CLIENT_ID=fake-client", "TWI_TWITCH_OAUTH_TOKEN=fake-token")
	deps := Dependencies(environ)
	deps.OpenDelivery = func(context.Context, config.Config, credentials.Resolution, cli.DeliverySettings) (*producer.Service, error) {
		return producer.New(producer.Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: authorization, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }), Quota: permitFunc(func(context.Context, string, string, producer.Role) error { return nil }), Sender: send})
	}
	return runCLI(t, deps, environ, append([]string{"produce"}, args...)...)
}

// T-186: Twitch answering the producer's JOIN with a refusing NOTICE is a
// definitive rejection. The receipt reports rejected with the NOTICE msg-id
// and produce exits 5, not the unknown/4 of an ambiguous transport failure.
func TestIRCJoinRefusalIsARejection(t *testing.T) {
	t.Parallel()
	result := produceOver(t, transportAuth{}, func(context.Context, producer.Request) (producer.Acknowledgement, error) {
		return ircAcknowledgement(&irc.JoinRefusedError{Channel: "alpha", Notice: "msg_banned"})
	}, "-t", "alpha", "--transport", "irc", "-m", "hi")

	var receipt struct {
		Status     string `json:"status"`
		DropReason struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"drop_reason"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &receipt); err != nil {
		t.Fatalf("receipt %q: %v (stderr %s)", result.stdout, err, result.stderr)
	}
	if result.code != 5 || receipt.Status != "rejected" || receipt.DropReason.Code != "msg_banned" || !strings.Contains(receipt.DropReason.Message, "refused to join #alpha") {
		t.Fatalf("code=%d receipt=%+v; want exit 5, rejected, drop reason msg_banned", result.code, receipt)
	}
}

// refreshCountingAuth counts refreshes so a test can see whether an IRC send
// failure earned the one refresh-and-retry Deliver allows.
type refreshCountingAuth struct {
	transportAuth
	refreshes *int
}

func (a refreshCountingAuth) Refresh(context.Context) error { *a.refreshes++; return nil }

// NET-021: an IRC send has no HTTP status. An auth failure still earns one
// refresh and retry, and ends rejected with exit 3; any other IRC failure is
// an unknown outcome with exit 4.
func TestIRCSendFailureClassification(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name                               string
		failures                           []error
		wantStatus                         string
		wantCode, wantSends, wantRefreshes int
	}{
		{"auth failure then success", []error{twitch.ErrAuthFailed, nil}, "unconfirmed", 0, 2, 1},
		{"auth failure persists", []error{twitch.ErrAuthFailed, twitch.ErrAuthFailed}, "rejected", 3, 2, 1},
		{"not connected", []error{twitch.ErrNotConnected}, "unknown", 4, 1, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			sends, refreshes := 0, 0

			result := produceOver(t, refreshCountingAuth{refreshes: &refreshes}, func(context.Context, producer.Request) (producer.Acknowledgement, error) {
				failure := tt.failures[sends]
				sends++
				return ircAcknowledgement(failure)
			}, "-t", "alpha", "--transport", "irc", "-m", "hi")

			var receipt struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal([]byte(result.stdout), &receipt)
			if receipt.Status != tt.wantStatus || result.code != tt.wantCode || sends != tt.wantSends || refreshes != tt.wantRefreshes {
				t.Fatalf("receipt=%+v code=%d sends=%d refreshes=%d (stderr %s)", receipt, result.code, sends, refreshes, result.stderr)
			}
		})
	}
}

// NET-021: a Helix receipt maps onto the acknowledgement field by field, and
// a drop reason appears only when Twitch gave one.
func TestHelixAcknowledgementMapsTheReceipt(t *testing.T) {
	t.Parallel()
	sent := helixAcknowledgement(twitch.SendReceipt{MessageID: "42", Sent: true})
	if sent.MessageID != "42" || !sent.Sent || sent.DropReason != nil || sent.Unconfirmed {
		t.Fatalf("sent receipt mapped to %+v", sent)
	}

	dropped := helixAcknowledgement(twitch.SendReceipt{DropCode: "msg_duplicate", DropMessage: "duplicate"})

	if dropped.Sent || dropped.DropReason == nil || *dropped.DropReason != (automation.DropReason{Code: "msg_duplicate", Message: "duplicate"}) {
		t.Fatalf("dropped receipt mapped to %+v", dropped)
	}
}
