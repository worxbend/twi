package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// newProducerDelivery builds its runtimeauth manager against real Twitch.
// These cases pin the paths that fail before any network call; transport
// selection is tested through the newUserProducerDelivery seam
// (producer_delivery_test.go).

func TestNewProducerDeliveryRejectsMissingTokenBeforeNetwork(t *testing.T) {
	t.Parallel()
	for _, transport := range []automation.Transport{automation.TransportHelix, automation.TransportIRC} {
		t.Run(string(transport), func(t *testing.T) {
			cfg := config.Default()
			settings := DeliverySettings{Transport: transport, ConnectTimeout: time.Second, RequestTimeout: time.Second}

			delivery, err := newProducerDelivery(context.Background(), cfg, credentials.Resolution{}, settings)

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
			settings := DeliverySettings{Auth: "app", SenderLogin: "bot", ConnectTimeout: tt.connectTimeout, RequestTimeout: time.Second}

			delivery, err := newProducerDelivery(context.Background(), cfg, credentials.Resolution{}, settings)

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

func TestChatSenderReportsCredentialStoreFailureAsLocalStorage(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	r.newCredentialStore = func() (storage.CredentialStore, error) { return nil, errors.New("store unreadable") }
	var stderr bytes.Buffer

	sender, code := r.chatSender(context.Background(), config.Default(), "", &stderr)

	if sender != nil || code != exitLocalIO || stderr.String() != "load credentials: store unreadable\n" {
		t.Fatalf("chatSender = %v, %d, stderr %q; want nil, exit 7 and the store error", sender, code, stderr.String())
	}
}

// CLI-003 (flipped by T-023): newAcknowledgedSender goes through the
// r.openDelivery seam with the caller's credential status, so a fake
// delivery observes it without any network call.
func TestNewAcknowledgedSenderUsesProducerDeliverySeam(t *testing.T) {
	t.Parallel()
	deliveryErr := errors.New("delivery unavailable")
	status := credentials.Resolution{Present: true, Label: "saved login"}
	var gotStatus credentials.Resolution
	r := newTestRunner(t)
	r.openDelivery = func(_ context.Context, _ config.Config, got credentials.Resolution, _ DeliverySettings) (*producer.Service, error) {
		gotStatus = got
		return nil, deliveryErr
	}

	sender, err := r.newAcknowledgedSender(context.Background(), config.Default(), status)

	if sender != nil || !errors.Is(err, deliveryErr) {
		t.Fatalf("newAcknowledgedSender = %v, %v; want nil and the seam's error", sender, err)
	}
	if gotStatus.Label != status.Label || !gotStatus.Present {
		t.Fatalf("seam got status %+v, want the caller's %+v", gotStatus, status)
	}
}

// CLI-005: live chat resolves saved credentials once and hands that status to
// the acknowledged sender, so the sender's runtimeauth manager can reload and
// persist rotated tokens.
func TestLiveChatAllowSendKeepsSavedTokenRefreshPersistence(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installMemoryCredentialStore(r)
	if err := store.SaveCredentials(context.Background(), storage.CredentialRecord{Login: "saved", ClientID: "saved-client", AccessToken: secret.NewSecret("saved-access"), RefreshToken: secret.NewSecret("saved-refresh")}); err != nil {
		t.Fatal(err)
	}
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationValid,
			Identity: auth.TokenIdentity{Login: "saved"},
			Scopes:   []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		}})
	}
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		return livechattest.NewFake(1), nil
	}
	var senderAuth runtimeauth.Config
	r.openDelivery = func(_ context.Context, cfg config.Config, status credentials.Resolution, _ DeliverySettings) (*producer.Service, error) {
		configureStoredRuntimeAuth(&senderAuth, cfg, status)
		return nil, errors.New("delivery stopped by test")
	}

	runCLI(t, r, "chat", "--allow-send", "--config", t.TempDir()+"/missing.toml", "--channel", "someone")

	if senderAuth.Reload == nil || senderAuth.Persist == nil {
		t.Fatalf("sender runtimeauth Reload set %t, Persist set %t; want both set for the saved token", senderAuth.Reload != nil, senderAuth.Persist != nil)
	}
	// Persist is the only rule that writes refreshed tokens (CLI-006): it
	// rotates both tokens, stamps the expiry and update time (SEC-012) and
	// keeps the saved identity.
	refreshedAt := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	rotation := auth.RefreshResult{AccessToken: "oauth:rotated-access", RefreshToken: "rotated-refresh", ExpiresAt: refreshedAt.Add(4 * time.Hour), RefreshedAt: refreshedAt}
	if err := senderAuth.Persist(context.Background(), "oauth:saved-access", rotation); err != nil {
		t.Fatalf("Persist returned error: %v", err)
	}
	saved, ok, err := store.LoadCredentials(context.Background())
	if err != nil || !ok {
		t.Fatalf("LoadCredentials = ok %t, err %v; want the persisted record", ok, err)
	}
	if saved.AccessToken.Reveal() != "oauth:rotated-access" || saved.RefreshToken.Reveal() != "rotated-refresh" {
		t.Fatal("saved record does not hold the rotated tokens")
	}
	if !saved.ExpiresAt.Equal(rotation.ExpiresAt) || !saved.UpdatedAt.Equal(refreshedAt) {
		t.Fatalf("saved expiry %v updated %v, want %v and %v", saved.ExpiresAt, saved.UpdatedAt, rotation.ExpiresAt, refreshedAt)
	}
	if saved.Login != "saved" || saved.ClientID != "saved-client" {
		t.Fatalf("saved identity = (%q, %q), want the stored (saved, saved-client)", saved.Login, saved.ClientID)
	}
}

// The acknowledged Helix sender refuses /me before reaching the delivery
// service, and ircSendingSource routes every send through it.
func TestAcknowledgedSenderRefusesActions(t *testing.T) {
	t.Parallel()
	sender := &acknowledgedSender{}
	tests := []struct {
		name   string
		source livechat.Sender
	}{
		{name: "acknowledged sender", source: sender},
		{name: "irc sending source", source: &ircSendingSource{sender: sender}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := tt.source.Send(context.Background(), livechat.SendRequest{Channel: "alpha", Text: "waves", Action: true})

			if err == nil || err.Error() != "acknowledged Helix sender does not support /me actions" || result != (livechat.SendResult{}) {
				t.Fatalf("Send(action) = %+v, %v; want empty result and the /me refusal", result, err)
			}
		})
	}
}

// T-186: Twitch answering the producer's JOIN with a refusing NOTICE is a
// definitive rejection. The receipt reports rejected with the NOTICE msg-id
// and produce exits 5, not the unknown/4 of an ambiguous transport failure.
func TestIRCJoinRefusalIsARejection(t *testing.T) {
	t.Parallel()
	runner := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=fake-client", "TWI_TWITCH_OAUTH_TOKEN=fake-token")
	runner.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
		return producer.New(producer.Config{Auth: transportAuth{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }), Quota: permitFunc(func(context.Context, string, string, sendquota.Role) error { return nil }), Sender: sendFunc(func(context.Context, producer.Request) (producer.Acknowledgement, error) {
			return ircAcknowledgement(&irc.JoinRefusedError{Channel: "alpha", Notice: "msg_banned"})
		})})
	}
	var stdout, stderr bytes.Buffer

	code := runner.RunContext(context.Background(), []string{"produce", "-t", "alpha", "--transport", "irc", "-m", "hi"}, strings.NewReader(""), &stdout, &stderr)

	var receipt struct {
		Status     string `json:"status"`
		DropReason struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"drop_reason"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &receipt); err != nil {
		t.Fatalf("receipt %q: %v (stderr %s)", stdout.String(), err, stderr.String())
	}
	if code != 5 || receipt.Status != "rejected" || receipt.DropReason.Code != "msg_banned" || !strings.Contains(receipt.DropReason.Message, "refused to join #alpha") {
		t.Fatalf("code=%d receipt=%+v; want exit 5, rejected, drop reason msg_banned", code, receipt)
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
			service, err := producer.New(producer.Config{Auth: refreshCountingAuth{refreshes: &refreshes}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }), Quota: permitFunc(func(context.Context, string, string, sendquota.Role) error { return nil }), Sender: sendFunc(func(context.Context, producer.Request) (producer.Acknowledgement, error) {
				failure := tt.failures[sends]
				sends++
				return ircAcknowledgement(failure)
			})})
			if err != nil {
				t.Fatal(err)
			}

			receipt, outcome := service.Deliver(context.Background(), producer.Message{Channel: "alpha", Text: "hi"})

			code := int(outcomeExit(outcome))
			if receipt.Status != tt.wantStatus || code != tt.wantCode || sends != tt.wantSends || refreshes != tt.wantRefreshes {
				t.Fatalf("receipt=%+v code=%d sends=%d refreshes=%d", receipt, code, sends, refreshes)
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
