package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

// newProducerDelivery builds its runtimeauth manager and Helix clients
// itself; there is no factory seam to observe transport selection (needs-check:
// T-110 adds producer ports). These cases pin the paths that fail before any
// network call.

func TestNewProducerDeliveryRejectsMissingTokenBeforeNetwork(t *testing.T) {
	for _, transport := range []string{"helix", "irc"} {
		t.Run(transport, func(t *testing.T) {
			cfg := config.Default()
			opts := producerOptions{transport: transport, dataOptions: dataOptions{connectTimeout: time.Second}, timeout: time.Second}

			delivery, err := newProducerDelivery(context.Background(), cfg, credentialLoadStatus{}, opts)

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
	tests := []struct {
		name               string
		clientID, secret   string
		connectTimeout     time.Duration
		wantErr            error
		wantDetailFragment string
	}{
		{name: "missing app credentials", connectTimeout: time.Second, wantErr: twitch.ErrAuthFailed, wantDetailFragment: "requires client ID and client secret"},
		// The token client reports the expired deadline as an unavailable
		// endpoint and does not wrap the context error.
		{name: "expired setup deadline", clientID: "client", secret: "secret", connectTimeout: 0, wantDetailFragment: "app token endpoint unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Twitch.ClientID, cfg.Twitch.ClientSecret = tt.clientID, tt.secret
			opts := producerOptions{authMode: "app", senderLogin: "bot", dataOptions: dataOptions{connectTimeout: tt.connectTimeout}, timeout: time.Second}

			delivery, err := newProducerDelivery(context.Background(), cfg, credentialLoadStatus{}, opts)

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

func TestNewAcknowledgedSenderPropagatesCredentialStoreFailure(t *testing.T) {
	storeErr := errors.New("store unreadable")
	r := newRunner()
	r.newCredentialStore = func() (storage.CredentialStore, error) { return nil, storeErr }

	sender, err := r.newAcknowledgedSender(context.Background(), config.Default())

	if sender != nil || !errors.Is(err, storeErr) {
		t.Fatalf("newAcknowledgedSender = %v, %v; want nil and the store error", sender, err)
	}
}

// CLI-003: newAcknowledgedSender calls newProducerDelivery directly, not the
// r.producerDelivery seam, so only paths that fail before the network are
// reachable here.
func TestNewAcknowledgedSenderRejectsMissingToken(t *testing.T) {
	r := newRunner()
	r.newCredentialStore = func() (storage.CredentialStore, error) { return nil, nil }

	sender, err := r.newAcknowledgedSender(context.Background(), config.Default())

	if sender != nil || !errors.Is(err, twitch.ErrAuthFailed) {
		t.Fatalf("newAcknowledgedSender = %v, %v; want nil and an auth failure", sender, err)
	}
}

// The acknowledged Helix sender refuses /me before reaching the delivery
// service, and ircSendingSource routes every send through it.
func TestAcknowledgedSenderRefusesActions(t *testing.T) {
	sender := &acknowledgedSender{}
	tests := []struct {
		name   string
		source app.ChatSender
	}{
		{name: "acknowledged sender", source: sender},
		{name: "irc sending source", source: &ircSendingSource{sender: sender}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := tt.source.Send(context.Background(), app.SendRequest{Channel: "alpha", Text: "waves", Action: true})

			if err == nil || err.Error() != "acknowledged Helix sender does not support /me actions" || result != (app.SendResult{}) {
				t.Fatalf("Send(action) = %+v, %v; want empty result and the /me refusal", result, err)
			}
		})
	}
}
