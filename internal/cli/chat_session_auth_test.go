package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// GAP2-2: live IRC chat builds one token manager and hands that same
// manager to its transports, to the --allow-send delivery and, through its
// Token, to the chat UI's Twitch API features. bootstrap's
// TestLiveChatSenderRefreshReachesTheNextIRCConnection pins what sharing it
// fixes.
func TestLiveChatSharesOneTokenManager(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=client", "TWI_TWITCH_OAUTH_TOKEN=oauth:sessiontoken")
	r.installValidLiveTokenValidator(t, "viewer")
	var built, transported, delivered *runtimeauth.Manager
	var sessionSink credentials.SecretSink
	newChatAuth := r.newChatAuth
	r.newChatAuth = func(cfg config.Config, status credentials.Resolution, secrets credentials.SecretSink) *runtimeauth.Manager {
		built, sessionSink = newChatAuth(cfg, status, secrets), secrets
		return built
	}
	r.newChatSource = func(_ context.Context, _ config.Config, manager *runtimeauth.Manager, _ debuglog.Logger, _ livechat.Recorder) (livechat.Source, error) {
		transported = manager
		return livechattest.NewFake(1), nil
	}
	r.openDelivery = func(_ context.Context, _ config.Config, _ credentials.Resolution, settings DeliverySettings) (*producer.Service, error) {
		delivered = settings.Session
		return nil, errors.New("delivery stopped by test")
	}

	runCLI(t, r, "chat", "--allow-send", "--config", t.TempDir()+"/missing.toml", "--channel", "someone")

	if built == nil || transported != built || delivered != built {
		t.Fatalf("token managers: built %p, transports %p, delivery %p; want one", built, transported, delivered)
	}
	if sessionSink == nil {
		t.Fatal("the session's token manager learns no secrets")
	}

	// The stopped delivery ends that run before the UI, so the UI features
	// are seen on a run without --allow-send.
	var token func() string
	r.newLiveClientOptions = func(_ config.Config, tokenSource func() string) app.ClientOptions {
		token = tokenSource
		return app.ClientOptions{}
	}
	r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return nil }

	if run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "someone"); run.code != 0 {
		t.Fatalf("chat = %d, stderr %q", run.code, run.stderr)
	}
	if transported != built || token == nil || token() != built.Token() || built.Token() == "" {
		t.Fatal("the Twitch API features do not read the session manager's token")
	}
}

// GAP2-2 on `twi chat --transport eventsub --allow-send`: every reader the
// TUI opens holds its token manager in one SessionAuth, and the sender, of
// the same account, gets the manager the first reader built there.
// bootstrap's TestEventSubChatReadersAndSenderShareOneManager pins what
// sharing it fixes.
func TestEventSubChatSenderSharesTheReaderManager(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=client", "TWI_TWITCH_OAUTH_TOKEN=oauth:sessiontoken")
	var read, delivered *runtimeauth.Manager
	r.newReader = func(cfg config.Config, _ credentials.Resolution, req ReaderRequest) (*chatservice.Service, error) {
		if req.Session == nil {
			return nil, errors.New("the TUI's reader request holds no token manager")
		}
		read = req.Session.Manager(func() *runtimeauth.Manager {
			return runtimeauth.New(runtimeauth.Config{Credentials: cfg.Twitch.TokenCredentials()})
		})
		return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil }})
	}
	r.openDelivery = func(_ context.Context, _ config.Config, _ credentials.Resolution, settings DeliverySettings) (*producer.Service, error) {
		delivered = settings.Session
		return nil, errors.New("delivery stopped by test")
	}

	run := runCLI(t, r, "chat", "--transport", "eventsub", "--allow-send", "--config", filepath.Join(t.TempDir(), "missing.toml"), "--channel", "alpha")

	if read == nil || delivered != read {
		t.Fatalf("token managers: reader %p, delivery %p; want one (code %d, stderr %q)", read, delivered, run.code, run.stderr)
	}
}

// RUN-6: only the TUI's EventSub reader asks for the interactive reconnect
// budget. consume and record keep the headless one.
func TestOnlyTheChatReaderReconnectsUntilQuit(t *testing.T) {
	t.Parallel()
	missing := func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing.toml") }
	for _, tt := range []struct {
		name string
		args func(t *testing.T) []string
		want bool
	}{
		{name: "consume", args: func(t *testing.T) []string { return []string{"consume", "--config", missing(t), "--channel", "alpha"} }},
		{name: "record", args: func(t *testing.T) []string {
			return []string{"record", "--config", missing(t), "--channel", "alpha", "--history", filepath.Join(t.TempDir(), "history.db")}
		}},
		{name: "chat eventsub", want: true, args: func(t *testing.T) []string {
			return []string{"chat", "--config", missing(t), "--channel", "alpha", "--transport", "eventsub"}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			var got []ReaderRequest
			r.openReader = func(_ context.Context, req ReaderRequest) (*chatservice.Service, error) {
				got = append(got, req)
				return nil, errNotWired
			}

			runCLI(t, r, tt.args(t)...)

			if len(got) != 1 || got[0].Interactive != tt.want {
				t.Fatalf("reader requests %+v, want one with Interactive=%t", got, tt.want)
			}
		})
	}
}

// RUN-6: a headless reader on chatservice's default budget still ends after
// five refused reconnects, and consume and record exit 4 for it, so their
// service manager restarts them (docs/operations.md). consume, which
// otherwise stops at the gap, rides it out with --allow-partial.
func TestHeadlessCommandsExitAfterFiveFailedReconnects(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		run  func(r *runner, ctx context.Context, inv invocation) exitCode
		args []string
	}{
		{name: "consume", run: (*runner).runConsume, args: []string{"--channel", "alpha", "--allow-partial"}},
		{name: "record", run: (*runner).runRecord, args: []string{"--channel", "alpha"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var dials atomic.Int32
				r := newTestRunner(t)
				r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
					return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) {
						if dials.Add(1) > 1 {
							return nil, errors.New("dial refused")
						}
						return droppedReader{}, nil
					}})
				}
				r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) { return &noopHistoryWriteStore{}, nil }
				var stdout, stderr bytes.Buffer

				code := tt.run(r, t.Context(), invocation{args: tt.args, stdout: &stdout, stderr: &stderr})

				if code != exitUnavailable || dials.Load() != 6 {
					t.Fatalf("code %d after %d dials, stderr %q; want %d after the first and five refused", code, dials.Load(), stderr.String(), exitUnavailable)
				}
			})
		})
	}
}

// droppedReader readies alpha, then its connection drops.
type droppedReader struct{}

func (droppedReader) Close() error { return nil }
func (droppedReader) Connect(context.Context) (<-chan twitch.Event, error) {
	events := make(chan twitch.Event, 1)
	events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
	close(events)
	return events, nil
}
