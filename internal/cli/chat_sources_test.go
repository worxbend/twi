package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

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
// persist rotated tokens. bootstrap's TestStoredRuntimeAuthPersistsRotations
// pins what that status enables.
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
	var senderStatus credentials.Resolution
	r.openDelivery = func(_ context.Context, _ config.Config, status credentials.Resolution, _ DeliverySettings) (*producer.Service, error) {
		senderStatus = status
		return nil, errors.New("delivery stopped by test")
	}

	runCLI(t, r, "chat", "--allow-send", "--config", t.TempDir()+"/missing.toml", "--channel", "someone")

	if senderStatus.Source != credentials.SourceStore || senderStatus.Store != storage.CredentialStore(store) {
		t.Fatalf("sender status source %v, store %v; want the saved store's status", senderStatus.Source, senderStatus.Store)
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

func TestHistorySourceReplaysFollowsAndCannotSend(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "history.sqlite3")
	writer, err := sqlite.OpenWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	record := automation.Record{SchemaVersion: 1, Type: "message", ID: "first", Channel: automation.Channel{Login: "alpha"}, Author: automation.Author{Login: "viewer"}, Text: "first observed message", EventAt: time.Now().UTC(), ReceivedAt: time.Now().UTC(), Transport: "irc"}
	if _, _, err := writer.Append(ctx, record); err != nil {
		t.Fatal(err)
	}
	source, err := livechat.NewHistorySource(ctx, sqliteHistory.historySourceOpener(path), []string{"#Alpha"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if _, ok := any(source).(livechat.Sender); ok {
		t.Fatal("history reader unexpectedly implements sends")
	}
	receive := func(want string) {
		t.Helper()
		select {
		case message := <-source.Messages():
			if message.ID != want {
				t.Fatalf("message=%+v wantID=%s", message, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("history message timed out")
		}
	}
	receive("first")
	// This append crosses the frozen replay boundary; following must emit it once.
	record.ID = "second"
	record.Text = "second observed message"
	record.ReceivedAt = time.Now().UTC()
	record.EventAt = record.ReceivedAt
	if _, _, err := writer.Append(ctx, record); err != nil {
		t.Fatal(err)
	}
	receive("second")
	moderation := automation.Record{SchemaVersion: 1, Type: string(twitch.ModerationMessageDeleted), Channel: record.Channel, TargetMessageID: "second", ReceivedAt: time.Now().UTC(), EventAt: time.Now().UTC()}
	if _, _, err := writer.Append(ctx, moderation); err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-source.Moderations():
		if event.TargetMessageID != "second" {
			t.Fatalf("moderation=%+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follow moderation timed out")
	}
	select {
	case duplicate := <-source.Messages():
		t.Fatalf("duplicate message=%+v", duplicate)
	default:
	}
}

// The TUI sender reports a delivery by its Outcome: accepted with a time, a
// local rate refusal as twitch.ErrRateLimited, anything else as a redacted
// send error carrying the drop message.
func TestAcknowledgedSenderMapsOutcomes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name        string
		quota       error
		wantErr     error
		wantText    string
		wantLimited bool
	}{
		{name: "accepted"},
		{name: "rate limited", quota: sendquota.ErrLimited, wantErr: twitch.ErrRateLimited, wantLimited: true},
		{name: "quota failure", quota: errors.New("journal unreadable"), wantText: "Twitch send rejected: send permit unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			delivery, err := producer.New(producer.Config{Auth: transportAuth{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
				Quota: permitFunc(func(context.Context, string, string, sendquota.Role) error { return tt.quota }),
				Sender: sendFunc(func(context.Context, producer.Request) (producer.Acknowledgement, error) {
					return producer.Acknowledgement{MessageID: "m1", Sent: true}, nil
				})})
			if err != nil {
				t.Fatal(err)
			}

			result, err := (&acknowledgedSender{delivery: delivery}).Send(context.Background(), livechat.SendRequest{Channel: "alpha", Text: "hi"})

			switch {
			case tt.quota == nil && (err != nil || result.MessageID != "m1" || result.AcceptedAt.IsZero()):
				t.Fatalf("accepted send = %+v, %v", result, err)
			case tt.wantErr != nil && (!errors.Is(err, tt.wantErr) || !result.RateLimited || result.Detail != "send permit unavailable"):
				t.Fatalf("rate-limited send = %+v, %v", result, err)
			case tt.wantText != "" && (err == nil || err.Error() != tt.wantText || result.RateLimited):
				t.Fatalf("failed send = %+v, %v; want error %q", result, err, tt.wantText)
			}
		})
	}
}
