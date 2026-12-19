package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/sqlite"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func liveChatTestRunner(t *testing.T, extraEnv ...string) *runner {
	t.Helper()
	env := append([]string{"TWI_TWITCH_OAUTH_TOKEN=oauth:token-fixture"}, extraEnv...)
	r := newTestRunner(t, env...)
	r.installValidLiveTokenValidator(t, "viewer")
	r.newChatSource = func(context.Context, config.Config, *runtimeauth.Manager, debuglog.Logger, livechat.Recorder) (livechat.Source, error) {
		return livechattest.NewFake(1), nil
	}
	return r
}

func TestChatAutomaticRecordingDefaultOff(t *testing.T) {
	t.Parallel()
	r := liveChatTestRunner(t)
	opened := false
	r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
		opened = true
		return &noopHistoryWriteStore{}, nil
	}
	var got app.ClientOptions
	r.runLiveChat = func(_ io.Writer, _ config.Config, _ livechat.Source, opts app.ClientOptions) error {
		got = opts
		return nil
	}
	run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha")
	if run.code != 0 || opened || got.Recorder != nil || got.StartupNotice != "" {
		t.Fatalf("code=%d opened=%v opts=%+v stderr=%q", run.code, opened, got, run.stderr)
	}
}

func TestChatAutomaticRecordingFromConfigAndEnv(t *testing.T) {
	t.Parallel()
	t.Run("config record_history opens default store", func(t *testing.T) {
		t.Parallel()
		cfgPath := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(cfgPath, []byte("record_history = true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		r := liveChatTestRunner(t)
		gotPath := "unset"
		r.openHistoryWriter = func(_ context.Context, path string) (HistoryWriteStore, error) {
			gotPath = path
			return &noopHistoryWriteStore{}, nil
		}
		var got app.ClientOptions
		r.runLiveChat = func(_ io.Writer, _ config.Config, _ livechat.Source, opts app.ClientOptions) error {
			got = opts
			return nil
		}
		run := runCLI(t, r, "chat", "--config", cfgPath, "--channel", "alpha")
		if run.code != 0 || gotPath != "" || got.Recorder == nil || got.StartupNotice != "" {
			t.Fatalf("code=%d path=%q opts=%+v stderr=%q", run.code, gotPath, got, run.stderr)
		}
	})

	t.Run("env TWI_RECORD_HISTORY and history_path open configured path", func(t *testing.T) {
		t.Parallel()
		wantPath := filepath.Join(t.TempDir(), "custom.db")
		r := liveChatTestRunner(t, "TWI_RECORD_HISTORY=true", "TWI_HISTORY_PATH="+wantPath)
		var gotPath string
		r.openHistoryWriter = func(_ context.Context, path string) (HistoryWriteStore, error) {
			gotPath = path
			return &noopHistoryWriteStore{}, nil
		}
		r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return nil }
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha")
		if run.code != 0 || gotPath != wantPath {
			t.Fatalf("code=%d path=%q want=%q stderr=%q", run.code, gotPath, wantPath, run.stderr)
		}
	})
}

func TestChatNoRecordHistoryFlag(t *testing.T) {
	t.Parallel()
	t.Run("disables config recording", func(t *testing.T) {
		t.Parallel()
		r := liveChatTestRunner(t, "TWI_RECORD_HISTORY=true")
		opened := false
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			opened = true
			return &noopHistoryWriteStore{}, nil
		}
		r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return nil }
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha", "--no-record-history")
		if run.code != 0 || opened {
			t.Fatalf("code=%d opened=%v stderr=%q", run.code, opened, run.stderr)
		}
	})

	t.Run("conflicts with record-history", func(t *testing.T) {
		t.Parallel()
		r := liveChatTestRunner(t)
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--record-history", filepath.Join(t.TempDir(), "h.db"), "--no-record-history")
		if run.code != int(exitUsage) || !strings.Contains(run.stderr, "conflicts") {
			t.Fatalf("code=%d stderr=%q, want usage conflict", run.code, run.stderr)
		}
	})
}

func TestChatAutomaticRecordingBusyWriterDegrades(t *testing.T) {
	t.Parallel()
	t.Run("IRC degrades with notice", func(t *testing.T) {
		t.Parallel()
		r := liveChatTestRunner(t, "TWI_RECORD_HISTORY=true")
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return nil, history.ErrWriterBusy
		}
		var got app.ClientOptions
		r.runLiveChat = func(_ io.Writer, _ config.Config, _ livechat.Source, opts app.ClientOptions) error {
			got = opts
			return nil
		}
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha")
		if run.code != 0 || got.Recorder != nil || got.StartupNotice != historyBusyNotice {
			t.Fatalf("code=%d recorder=%v notice=%q stderr=%q", run.code, got.Recorder, got.StartupNotice, run.stderr)
		}
	})

	t.Run("EventSub degrades with notice", func(t *testing.T) {
		t.Parallel()
		r := newTestRunner(t, "TWI_RECORD_HISTORY=true")
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return nil, history.ErrWriterBusy
		}
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil }})
		}
		var got app.ClientOptions
		r.runLiveChat = func(_ io.Writer, _ config.Config, _ livechat.Source, opts app.ClientOptions) error {
			got = opts
			return nil
		}
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--transport", "eventsub", "--channel", "alpha")
		if run.code != 0 || got.Recorder != nil || got.StartupNotice != historyBusyNotice {
			t.Fatalf("code=%d recorder=%v notice=%q stderr=%q", run.code, got.Recorder, got.StartupNotice, run.stderr)
		}
	})
}

func TestChatRecordingStorageErrorsFailClosed(t *testing.T) {
	t.Parallel()
	t.Run("explicit record-history busy writer keeps exit 7", func(t *testing.T) {
		t.Parallel()
		r := liveChatTestRunner(t)
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return nil, history.ErrWriterBusy
		}
		shellStarted := false
		r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error {
			shellStarted = true
			return nil
		}
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha", "--record-history", filepath.Join(t.TempDir(), "h.db"))
		if run.code != int(exitLocalIO) || shellStarted || !strings.Contains(run.stderr, history.ErrWriterBusy.Error()) {
			t.Fatalf("code=%d started=%v stderr=%q, want exit 7 without starting shell", run.code, shellStarted, run.stderr)
		}
	})

	t.Run("config non-busy storage failure still fails closed", func(t *testing.T) {
		t.Parallel()
		r := liveChatTestRunner(t, "TWI_RECORD_HISTORY=true")
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			return nil, errors.New("insecure directory")
		}
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha")
		if run.code != int(exitLocalIO) || !strings.Contains(run.stderr, "insecure directory") {
			t.Fatalf("code=%d stderr=%q, want exit 7", run.code, run.stderr)
		}
	})
}

func TestChatAutomaticRecordingSkipsMockAndHistory(t *testing.T) {
	t.Parallel()
	t.Run("mock skips silently", func(t *testing.T) {
		t.Parallel()
		r := newTestRunner(t, "TWI_RECORD_HISTORY=true")
		opened := false
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			opened = true
			return &noopHistoryWriteStore{}, nil
		}
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--mock", "--channel", "alpha")
		if run.code != 0 || opened {
			t.Fatalf("code=%d opened=%v stderr=%q", run.code, opened, run.stderr)
		}
	})

	t.Run("history skips silently", func(t *testing.T) {
		t.Parallel()
		path, _, _ := historyFixture(t, 1)
		r := newTestRunner(t, "TWI_RECORD_HISTORY=true")
		opened := false
		r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
			opened = true
			return &noopHistoryWriteStore{}, nil
		}
		r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return nil }
		run := runCLI(t, r, "chat", "--config", missingConfig(t), "--history", path, "--channel", "alpha")
		if run.code != 0 || opened {
			t.Fatalf("code=%d opened=%v stderr=%q", run.code, opened, run.stderr)
		}
	})
}

// recordingChatClient is a minimal twitch.ChatClient + ChannelJoiner that lets
// a CLI test drive startup and runtime-joined channel events through IRCSource.
type recordingChatClient struct {
	mu     sync.Mutex
	events chan twitch.Event
}

func (c *recordingChatClient) Connect(ctx context.Context) (<-chan twitch.Event, error) {
	out := make(chan twitch.Event, 16)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case ev := <-c.events:
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}
func (c *recordingChatClient) Send(context.Context, twitch.OutboundMessage) error { return nil }
func (c *recordingChatClient) Close() error                                       { return nil }
func (c *recordingChatClient) Part(context.Context, string) error                 { return nil }
func (c *recordingChatClient) Join(_ context.Context, channels ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, channel := range channels {
		c.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: channel}}
		c.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{
			ID: "msg-" + channel, Channel: channel, AuthorLogin: "viewer", Text: "hello " + channel, Timestamp: time.Now().UTC(),
		}}
	}
	return nil
}

func seedExpiredHistoryStore(t *testing.T, path string) {
	t.Helper()
	seed, err := sqlite.OpenWriterContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-2 * time.Hour)
	if _, _, err := seed.Append(t.Context(), automation.Record{
		SchemaVersion: 1, Type: "message", ID: "expired-before-tui",
		Channel: automation.Channel{ID: "alpha", Login: "alpha"}, Author: automation.Author{ID: "1", Login: "viewer"},
		Text: "stale", EventAt: old, ReceivedAt: old, Transport: "irc",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Prune(t.Context(), history.Retention{Age: time.Hour, MaxBytes: history.DefaultMaxBytes, Now: old}, false); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestChatAutomaticRecordingRuntimeJoinMaintenanceAndSessions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "private", "history.db")
	seedExpiredHistoryStore(t, path)

	r := newTestRunner(t, "TWI_TWITCH_OAUTH_TOKEN=oauth:token-fixture", "TWI_RECORD_HISTORY=true", "TWI_HISTORY_PATH="+path)
	r.installValidLiveTokenValidator(t, "viewer")
	r.maintenanceInterval = 25 * time.Millisecond
	client := &recordingChatClient{events: make(chan twitch.Event, 16)}
	r.newChatSource = func(ctx context.Context, cfg config.Config, _ *runtimeauth.Manager, logger debuglog.Logger, recorder livechat.Recorder) (livechat.Source, error) {
		return livechat.NewIRCSource(ctx, func(context.Context) (twitch.ChatClient, error) { return client, nil }, cfg.Chat.DefaultChannels, recorder, logger)
	}
	r.runLiveChat = func(_ io.Writer, _ config.Config, source livechat.Source, opts app.ClientOptions) error {
		defer source.Close()
		if opts.Recorder == nil {
			t.Error("expected recorder attached")
		}
		client.events <- twitch.Event{Kind: twitch.EventRoomState, RoomState: twitch.RoomState{Channel: "alpha"}}
		client.events <- twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{
			ID: "msg-alpha", Channel: "alpha", AuthorLogin: "viewer", Text: "hello alpha", Timestamp: time.Now().UTC(),
		}}
		if err := source.(livechat.ChannelJoiner).JoinChannel(t.Context(), "beta"); err != nil {
			return err
		}
		waitForSourceMessages(t, source, 2)
		time.Sleep(150 * time.Millisecond)
		return nil
	}

	if run := runCLI(t, r, "chat", "--config", missingConfig(t), "--channel", "alpha"); run.code != 0 {
		t.Fatalf("chat code=%d stderr=%q", run.code, run.stderr)
	}
	assertRecordedTUISession(t, r, path)
}

func waitForSourceMessages(t *testing.T, source livechat.Source, want int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for seen := range want {
		select {
		case <-source.Messages():
		case <-deadline:
			t.Fatalf("timed out waiting for %d messages, got %d", want, seen)
		}
	}
}

func assertRecordedTUISession(t *testing.T, r *runner, path string) {
	t.Helper()
	reader, err := sqlite.OpenContext(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	rows, _, err := reader.ReadAfter(t.Context(), history.Query{}, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Record.ID != "msg-alpha" || rows[1].Record.ID != "msg-beta" {
		t.Fatalf("stored rows = %+v, want [msg-alpha msg-beta] (expired pruned)", rows)
	}
	sessRun := runCLI(t, r, "history", "sessions", "--history", path)
	if sessRun.code != 0 {
		t.Fatalf("sessions code=%d stderr=%q", sessRun.code, sessRun.stderr)
	}
	var sess automation.HistorySession
	if err := json.Unmarshal([]byte(strings.TrimSpace(sessRun.stdout)), &sess); err != nil {
		t.Fatalf("unmarshal session %q: %v", sessRun.stdout, err)
	}
	if sess.Origin != "tui" || sess.Ended == nil || len(sess.Channels) != 2 {
		t.Fatalf("session = %+v, want ended tui session with 2 channels", sess)
	}
	if sess.Channels[0].Channel != "alpha" || sess.Channels[0].MessageCount != 1 || sess.Channels[1].Channel != "beta" || sess.Channels[1].MessageCount != 1 {
		t.Fatalf("session channels = %+v, want alpha(1) and beta(1)", sess.Channels)
	}
}
