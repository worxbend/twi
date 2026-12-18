package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func TestChatSenderReportsCredentialStoreFailureAsLocalStorage(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store unreadable") }
	var stderr bytes.Buffer

	sender, code := r.chatSender(t.Context(), config.Default(), "", nil, newChatSessionLog(config.Default(), debuglog.Logger{}, &stderr))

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

	sender, err := r.newAcknowledgedSender(t.Context(), sendAccount{cfg: config.Default(), status: status}, nil)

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
	if err := store.SaveCredentials(t.Context(), auth.SavedCredential{Login: "saved", ClientID: "saved-client", AccessToken: secret.NewSecret("saved-access"), RefreshToken: secret.NewSecret("saved-refresh")}); err != nil {
		t.Fatal(err)
	}
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationValid,
			Identity: auth.TokenIdentity{Login: "saved"},
			Scopes:   []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		}})
	}
	r.newChatSource = func(context.Context, config.Config, *runtimeauth.Manager, debuglog.Logger, livechat.Recorder) (livechat.Source, error) {
		return livechattest.NewFake(1), nil
	}
	var senderStatus credentials.Resolution
	r.openDelivery = func(_ context.Context, _ config.Config, status credentials.Resolution, _ DeliverySettings) (*producer.Service, error) {
		senderStatus = status
		return nil, errors.New("delivery stopped by test")
	}

	runCLI(t, r, "chat", "--allow-send", "--config", t.TempDir()+"/missing.toml", "--channel", "someone")

	if senderStatus.Source != credentials.SourceStore || senderStatus.Store != credentials.Store(store) {
		t.Fatalf("sender status source %v, store %v; want the saved store's status", senderStatus.Source, senderStatus.Store)
	}
}

// Live IRC chat with --allow-send hands its session to the sender's delivery
// as the secret sink, so a token the delivery installs is redacted from the
// session's stderr and its debug log, as the session's token manager's are.
func TestLiveChatAllowSendRedactsSenderRotatedTokens(t *testing.T) {
	t.Parallel()
	const rotatedSender = "rotatedsenderfixture"
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=client", "TWI_TWITCH_OAUTH_TOKEN=oauth:startaccessfixture")
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{Result: auth.TokenValidationResult{
			Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "viewer"}, Scopes: []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		}})
	}
	var sessionLog debuglog.Logger
	r.newChatSource = func(_ context.Context, _ config.Config, _ *runtimeauth.Manager, logger debuglog.Logger, _ livechat.Recorder) (livechat.Source, error) {
		sessionLog = logger
		return livechattest.NewFake(1), nil
	}
	r.openDelivery = func(_ context.Context, _ config.Config, _ credentials.Resolution, settings DeliverySettings) (*producer.Service, error) {
		if settings.Secrets == nil {
			return nil, errors.New("delivery settings carry no secret sink")
		}
		settings.Secrets.AddSecrets(secret.NewSecret(rotatedSender)) // as the delivery's token manager does on a refresh
		return nil, errors.New("sender validation failed for " + rotatedSender)
	}

	run := runCLI(t, r, "chat", "--allow-send", "--config", t.TempDir()+"/missing.toml", "--channel", "someone", "--debug-log", "--debug-log-path", filepath.Join(t.TempDir(), "debug.log"))

	if run.code != int(exitUnavailable) || !strings.Contains(run.stderr, "sender validation failed for") {
		t.Fatalf("Run returned %d, stderr %q; want %d and the sender failure", run.code, run.stderr, exitUnavailable)
	}
	if strings.Contains(run.stderr, rotatedSender) {
		t.Fatalf("stderr leaked the sender's rotated token: %q", run.stderr)
	}
	if !sessionLog.Enabled() || strings.Contains(sessionLog.Redact(rotatedSender), rotatedSender) {
		t.Fatal("the session's debug log did not learn the sender's rotated token")
	}
}

// The acknowledged Helix sender refuses /me before reaching the delivery
// service.
func TestAcknowledgedSenderRefusesActions(t *testing.T) {
	t.Parallel()
	result, err := (&acknowledgedSender{}).Send(t.Context(), livechat.SendRequest{Channel: "alpha", Text: "waves", Action: true})

	if err == nil || err.Error() != "acknowledged Helix sender does not support /me actions" || result != (livechat.SendResult{}) {
		t.Fatalf("Send(action) = %+v, %v; want empty result and the /me refusal", result, err)
	}
}

func openHistorySourceFollowFixture(t *testing.T) (*sqlite.Store, *livechat.HistorySource, automation.Record) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "history.sqlite3")
	writer, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = writer.Close() })
	now := time.Now().UTC()
	record := automation.Record{SchemaVersion: 1, Type: "message", ID: "first", Channel: automation.Channel{Login: "alpha"}, Author: automation.Author{Login: "viewer"}, Text: "first observed message", EventAt: now, ReceivedAt: now, Transport: "irc"}
	if _, _, err := writer.Append(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	source, err := livechat.NewHistorySource(t.Context(), sqliteHistory.historySourceOpener(t.Context(), path), []string{"#Alpha"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = source.Close() })
	return writer, source, record
}

func expectHistoryMessage(t *testing.T, source *livechat.HistorySource, want string) {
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

func TestHistorySourceReplaysFollowsAndCannotSend(t *testing.T) {
	t.Parallel()
	writer, source, record := openHistorySourceFollowFixture(t)
	if _, ok := any(source).(livechat.Sender); ok {
		t.Fatal("history reader unexpectedly implements sends")
	}
	expectHistoryMessage(t, source, "first")
	// This append crosses the frozen replay boundary; following must emit it once.
	record.ID = "second"
	record.Text = "second observed message"
	record.ReceivedAt = time.Now().UTC()
	record.EventAt = record.ReceivedAt
	if _, _, err := writer.Append(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	expectHistoryMessage(t, source, "second")
	moderation := automation.Record{SchemaVersion: 1, Type: string(twitch.ModerationMessageDeleted), Channel: record.Channel, TargetMessageID: "second", ReceivedAt: time.Now().UTC(), EventAt: time.Now().UTC()}
	if _, _, err := writer.Append(t.Context(), moderation); err != nil {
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
		{name: "rate limited", quota: producer.ErrLimited, wantErr: twitch.ErrRateLimited, wantLimited: true},
		{name: "quota failure", quota: errors.New("journal unreadable"), wantText: "Twitch send rejected: send permit unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			delivery, err := producer.New(producer.Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: transportAuth{}, Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
				Quota: permitFunc(func(context.Context, string, string, producer.Role) error { return tt.quota }),
				Sender: sendFunc(func(context.Context, producer.Request) (producer.Acknowledgement, error) {
					return producer.Acknowledgement{MessageID: "m1", Sent: true}, nil
				})})
			if err != nil {
				t.Fatal(err)
			}

			result, err := (&acknowledgedSender{delivery: delivery}).Send(t.Context(), livechat.SendRequest{Channel: "alpha", Text: "hi"})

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

func newClosingDelivery(t *testing.T, closed *int) *producer.Service {
	t.Helper()
	delivery, err := producer.New(producer.Config{
		Auth:           transportAuth{},
		LookupTimeout:  30 * time.Second,
		RefreshTimeout: 15 * time.Second,
		Resolver:       resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
		Quota:          permitFunc(func(context.Context, string, string, producer.Role) error { return nil }),
		Sender: sendFunc(func(context.Context, producer.Request) (producer.Acknowledgement, error) {
			return producer.Acknowledgement{Sent: true}, nil
		}),
		Close: func() error { *closed++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return delivery
}

func TestAcknowledgedSenderCloseIsNilSafeAndOnce(t *testing.T) {
	t.Parallel()
	var nilSender *acknowledgedSender
	if err := nilSender.Close(); err != nil {
		t.Fatalf("nilSender.Close() = %v", err)
	}
	if err := (&acknowledgedSender{}).Close(); err != nil {
		t.Fatalf("zero acknowledgedSender.Close() = %v", err)
	}
	closed := 0
	sender := &acknowledgedSender{delivery: newClosingDelivery(t, &closed)}
	if err := errors.Join(sender.Close(), sender.Close()); err != nil || closed != 1 {
		t.Fatalf("Close twice = %v, closed %d times; want nil and once", err, closed)
	}
}

// ARCH-5: live IRC chat with --allow-send hands the UI its chat source as
// is and the acknowledged sender as ClientOptions.Sender, whatever the
// source is, and closes the sender once the shell has ended.
func TestLiveChatPassesTheAcknowledgedSender(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=client", "TWI_TWITCH_OAUTH_TOKEN=oauth:sessiontoken")
	r.installValidLiveTokenValidator(t, "viewer")
	source := livechattest.NewFake(1)
	r.newChatSource = func(context.Context, config.Config, *runtimeauth.Manager, debuglog.Logger, livechat.Recorder) (livechat.Source, error) {
		return source, nil
	}
	closed := 0
	r.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
		return newClosingDelivery(t, &closed), nil
	}
	var shown livechat.Source
	var gotOpts app.ClientOptions
	r.runLiveChat = func(_ io.Writer, _ config.Config, client livechat.Source, opts app.ClientOptions) error {
		shown, gotOpts = client, opts
		if closed != 0 {
			t.Error("the sender closed before the shell ended")
		}
		return nil
	}

	run := runCLI(t, r, "chat", "--allow-send", "--config", t.TempDir()+"/missing.toml", "--channel", "someone")

	if run.code != 0 {
		t.Fatalf("code = %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if shown != livechat.Source(source) {
		t.Fatalf("the UI got %T, want the chat source itself", shown)
	}
	if _, ok := gotOpts.Sender.(*acknowledgedSender); !ok || closed != 1 {
		t.Fatalf("Sender = %T, closed %d times; want the acknowledged sender, closed once", gotOpts.Sender, closed)
	}
}

func TestHistoryAndServiceChatWireClientOptionsAndCloseSender(t *testing.T) {
	t.Parallel()
	path, _, _ := historyFixture(t, 1)
	for _, tt := range []struct {
		name string
		args []string
	}{
		{name: "history", args: []string{"chat", "--config", filepath.Join(t.TempDir(), "missing.toml"), "--channel", "alpha", "--history", path, "--allow-send"}},
		{name: "eventsub", args: []string{"chat", "--config", filepath.Join(t.TempDir(), "missing.toml"), "--channel", "alpha", "--transport", "eventsub", "--allow-send"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			closed := 0
			var gotOpts app.ClientOptions
			r := newTestRunner(t)
			installMemoryCredentialStore(r)
			r.notifier = stubSystemNotifier{}
			r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
				return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil }})
			}
			r.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
				return newClosingDelivery(t, &closed), nil
			}
			r.runLiveChat = func(_ io.Writer, _ config.Config, _ livechat.Source, opts app.ClientOptions) error {
				gotOpts = opts
				return nil
			}

			run := runCLI(t, r, tt.args...)

			if run.code != 0 {
				t.Fatalf("code = %d, want 0; stderr=%q", run.code, run.stderr)
			}
			if closed != 1 {
				t.Fatalf("sender closed = %d, want 1", closed)
			}
			if _, ok := gotOpts.Sender.(*acknowledgedSender); !ok {
				t.Fatalf("Sender = %T, want the acknowledged sender", gotOpts.Sender)
			}
			if _, ok := gotOpts.SystemNotifier.(stubSystemNotifier); !ok {
				t.Fatalf("SystemNotifier = %T, want stubSystemNotifier", gotOpts.SystemNotifier)
			}
			if gotOpts.Preferences == nil {
				t.Fatal("Preferences = nil, want cfg.PreferencesFile()")
			}
		})
	}
}
