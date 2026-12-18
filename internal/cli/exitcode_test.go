package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/privatefs"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// exitPin is one command failure class and the exit status RunContext
// returns for it. The table is the CLI-004 pin: it records the codes the
// commands return, so a change to any of them is deliberate.
type exitPin struct {
	name string
	// args prepares r and the environment, then returns the command line.
	args func(t *testing.T, r *runner) []string
	want int
	// stderr, when set, proves the case reached the intended failure path.
	stderr string
}

var exitPins = []exitPin{
	{name: "unknown command is usage", want: 2, args: fixedArgs("nope")},
	{name: "version with an argument is usage", want: 2, args: fixedArgs("version", "extra")},
	{name: "completion for an unknown shell is usage", want: 2, args: fixedArgs("completion", "tcsh")},
	{name: "config with an unknown subcommand is usage", want: 2, args: fixedArgs("config", "nope")},
	{name: "profile with an unknown subcommand is usage", want: 2, args: fixedArgs("profile", "nope")},
	{name: "account without a subcommand is usage", want: 2, args: fixedArgs("account")},
	{name: "doctor with an unknown flag is usage", want: 2, args: fixedArgs("doctor", "--nope")},
	{name: "setup with an unparsable config fails internally", want: 1, args: func(t *testing.T, _ *runner) []string {
		return []string{"setup", "--non-interactive", "--config", unparsableConfig(t)}
	}},

	{name: "chat with an unknown flag is usage", want: 2, args: fixedArgs("chat", "--nope")},
	{name: "chat with an unknown transport is usage", want: 2, args: fixedArgs("chat", "--transport", "smoke")},
	{name: "chat with an invalid account is usage", want: 2, args: fixedArgs("chat", "--account", "-bad")},
	{name: "chat mock with allow-send is usage", want: 2, args: fixedArgs("chat", "--mock", "--allow-send")},
	{name: "chat with an unparsable config fails internally", want: 1, args: func(t *testing.T, _ *runner) []string {
		return []string{"chat", "--config", unparsableConfig(t), "--channel", "example"}
	}},
	// T-199: saved credentials that fail to load are local storage, as in
	// produce and consume (was 1).
	{name: "chat credential store failure is local storage", want: 7, stderr: "load credentials: store broken", args: func(t *testing.T, r *runner) []string {
		r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store broken") }
		return liveChatArgs(t)
	}},
	{name: "chat without a token is a credential failure", want: 3, stderr: "missing Twitch credentials", args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return liveChatArgs(t)
	}},
	{name: "chat with an expired token is a credential failure", want: 3, stderr: "OAuth token expired", args: func(t *testing.T, r *runner) []string {
		withLiveToken(t, r, auth.TokenValidationExpired)
		return liveChatArgs(t)
	}},
	{name: "chat with an invalid channel is usage", want: 2, stderr: "invalid channel login", args: func(t *testing.T, r *runner) []string {
		withLiveToken(t, r, auth.TokenValidationValid)
		setEnv(r, "TWI_DEFAULT_CHANNELS=bad channel!")
		return []string{"chat", "--config", missingConfig(t)}
	}},
	{name: "chat IRC TUI failure fails internally", want: 1, stderr: "live chat: terminal gone", args: func(t *testing.T, r *runner) []string {
		withLiveToken(t, r, auth.TokenValidationValid)
		r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
			return livechattest.NewFake(1), nil
		}
		withFailingTUI(r)
		return liveChatArgs(t)
	}},
	{name: "chat history attach failure is local storage", want: 7, stderr: "history attachment:", args: func(t *testing.T, _ *runner) []string {
		return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", filepath.Join(t.TempDir(), "missing", "history.db")}
	}},
	{name: "chat history TUI failure fails internally", want: 1, stderr: "history chat: terminal gone", args: func(t *testing.T, r *runner) []string {
		path, _, _ := historyFixture(t, 1)
		withFailingTUI(r)
		return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", path}
	}},
	// Saved credentials that fail to load are local storage on every chat
	// path, as T-199 made live chat (was 4 here).
	{name: "chat history send credential store failure is local storage", want: 7, stderr: "load credentials: store broken", args: func(t *testing.T, r *runner) []string {
		path, _, _ := historyFixture(t, 1)
		r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store broken") }
		return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", path, "--allow-send"}
	}},
	// CLI-003: the history sender opens delivery through the openDelivery seam.
	{name: "chat history send delivery failure is unavailable", want: 4, stderr: "delivery stopped by test", args: func(t *testing.T, r *runner) []string {
		path, _, _ := historyFixture(t, 1)
		installMemoryCredentialStore(r)
		r.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
			return nil, errors.New("delivery stopped by test")
		}
		return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", path, "--allow-send"}
	}},
	// CLI-003: the history sender loads the --account store, not the default.
	{name: "chat history send named account store failure is local storage", want: 7, stderr: "load credentials: named store work broken", args: func(t *testing.T, r *runner) []string {
		path, _, _ := historyFixture(t, 1)
		r.newNamedCredentialStore = func(name string) (credentials.Store, error) {
			return nil, fmt.Errorf("named store %s broken", name)
		}
		return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--history", path, "--allow-send", "--account", "work"}
	}},
	// T-110: the EventSub reader is up; only the sender's credential load
	// fails (was 4).
	{name: "chat eventsub send credential store failure is local storage", want: 7, stderr: "load credentials: store broken", args: func(t *testing.T, r *runner) []string {
		r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
			return chatservice.New(chatservice.Config{Channels: twitchtest.MustChannels("alpha"), Factory: func(context.Context) (chatservice.Reader, error) { return joinOnlyReader{}, nil }})
		}
		r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store broken") }
		return []string{"chat", "--config", missingConfig(t), "--channel", "alpha", "--transport", "eventsub", "--allow-send"}
	}},
	// EventSub chat checks its selection before it opens a recorder or the
	// reader, as IRC chat does (was 7 with --record-history, else the
	// reader's class).
	{name: "chat eventsub with an invalid channel is usage", want: 2, stderr: "invalid channel login", args: func(t *testing.T, r *runner) []string {
		refuseServiceChatOpens(t, r)
		setEnv(r, "TWI_DEFAULT_CHANNELS=bad channel!")
		return []string{"chat", "--config", missingConfig(t), "--transport", "eventsub"}
	}},
	{name: "chat eventsub recording an invalid channel is usage", want: 2, stderr: "invalid channel login", args: func(t *testing.T, r *runner) []string {
		refuseServiceChatOpens(t, r)
		setEnv(r, "TWI_DEFAULT_CHANNELS=bad channel!")
		return []string{"chat", "--config", missingConfig(t), "--transport", "eventsub", "--record-history", filepath.Join(t.TempDir(), "history.db")}
	}},
	{name: "chat eventsub over the EventSub channel cap is usage", want: 2, stderr: fmt.Sprintf("EventSub supports up to %d selected channels", twitch.MaxEventSubReadChannels), args: func(t *testing.T, r *runner) []string {
		refuseServiceChatOpens(t, r)
		return []string{"chat", "--config", missingConfig(t), "--transport", "eventsub", "--channels", pinChannelList(twitch.MaxEventSubReadChannels + 1)}
	}},
	{name: "chat eventsub recording over the EventSub channel cap is usage", want: 2, stderr: fmt.Sprintf("EventSub supports up to %d selected channels", twitch.MaxEventSubReadChannels), args: func(t *testing.T, r *runner) []string {
		refuseServiceChatOpens(t, r)
		return []string{"chat", "--config", missingConfig(t), "--transport", "eventsub", "--channels", pinChannelList(twitch.MaxEventSubReadChannels + 1), "--record-history", filepath.Join(t.TempDir(), "history.db")}
	}},

	{name: "login with an unknown flag is usage", want: 2, args: fixedArgs("login", "--nope")},
	{name: "login with an unknown capability is usage", want: 2, args: fixedArgs("login", "--capability", "nope")},
	{name: "login with an invalid account is usage", want: 2, args: fixedArgs("login", "--account", "-bad")},
	{name: "login with an unparsable config fails internally", want: 1, args: func(t *testing.T, _ *runner) []string {
		return []string{"login", "--config", unparsableConfig(t)}
	}},
	{name: "login without a client ID is usage", want: 2, stderr: "validate login config: login requires TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID", args: func(t *testing.T, _ *runner) []string {
		return []string{"login", "--config", missingConfig(t)}
	}},
	{name: "login credential store failure is local storage", want: 7, stderr: "prepare credential storage: store broken", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store broken") }
		return []string{"login", "--config", missingConfig(t)}
	}},
	{name: "login without a credential store is local storage", want: 7, stderr: "prepare credential storage: credential store unavailable", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		r.newCredentialStore = func() (credentials.Store, error) { return nil, nil }
		return []string{"login", "--config", missingConfig(t)}
	}},
	{name: "login credential save failure is local storage", want: 7, stderr: "save credentials: disk full", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		installMemoryCredentialStore(r).SetErrors(nil, errors.New("disk full"), nil)
		installFakeLogin(t, r).flow.QueueComplete(fakeLoginSuccess("access", "refresh"), nil)
		return []string{"login", "--config", missingConfig(t)}
	}},
	{name: "login OAuth failure fails internally", want: 1, args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		installMemoryCredentialStore(r)
		installFakeLogin(t, r).flow.QueueComplete(auth.LoginResult{}, errors.New("provider rejected"))
		return []string{"login", "--config", missingConfig(t)}
	}},
	{name: "device login without a client ID is usage", want: 2, stderr: "validate login config: device login requires TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID", args: func(t *testing.T, _ *runner) []string {
		return []string{"login", "--device", "--config", missingConfig(t)}
	}},
	{name: "device login credential store failure is local storage", want: 7, stderr: "prepare credential storage: store broken", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store broken") }
		return []string{"login", "--device", "--config", missingConfig(t)}
	}},
	{name: "device login without a credential store is local storage", want: 7, stderr: "prepare credential storage: credential store unavailable", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		r.newCredentialStore = func() (credentials.Store, error) { return nil, nil }
		return []string{"login", "--device", "--config", missingConfig(t)}
	}},
	{name: "device login credential save failure is local storage", want: 7, stderr: "save credentials: disk full", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		installMemoryCredentialStore(r).SetErrors(nil, errors.New("disk full"), nil)
		r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceLoginStub{} }
		return []string{"login", "--device", "--config", missingConfig(t)}
	}},
	{name: "device login flow failure fails internally", want: 1, stderr: "complete device login", args: func(t *testing.T, r *runner) []string {
		withLoginClient(r)
		installMemoryCredentialStore(r)
		r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceWaitFailure{} }
		return []string{"login", "--device", "--config", missingConfig(t)}
	}},

	// T-106: logout deletes the saved credentials even when Twitch cannot
	// confirm the revocation, and then exits 4 so a script can tell.
	{name: "logout with an unknown flag is usage", want: 2, args: fixedArgs("logout", "--nope")},
	{name: "logout with an invalid account is usage", want: 2, args: fixedArgs("logout", "--account", "-bad")},
	{name: "logout with an unparsable config fails internally", want: 1, args: func(t *testing.T, r *runner) []string {
		installSavedDefault(r)
		return []string{"logout", "--config", unparsableConfig(t)}
	}},
	{name: "logout credential store failure is local storage", want: 7, stderr: "open credential store: store broken", args: func(t *testing.T, r *runner) []string {
		r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("store broken") }
		return []string{"logout", "--config", missingConfig(t)}
	}},
	{name: "logout without a credential store is local storage", want: 7, stderr: "open credential store: credential store unavailable", args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"logout", "--config", missingConfig(t)}
	}},
	{name: "logout revoke failure is unavailable", want: 4, stderr: "warning: could not revoke", args: func(t *testing.T, r *runner) []string {
		installSavedDefault(r)
		installFakeTwitchID(t, r, idAnswer{}, idDown)
		return []string{"logout", "--config", missingConfig(t)}
	}},
	{name: "account remove revoke failure is unavailable", want: 4, stderr: "warning: could not revoke", args: func(t *testing.T, r *runner) []string {
		installSavedNamed(t, r)
		installFakeTwitchID(t, r, idAnswer{}, idDown)
		return []string{"account", "remove", "work"}
	}},

	{name: "consume with an unknown flag is usage", want: 2, args: fixedArgs("consume", "--nope")},
	{name: "consume with an unparsable config is local storage", want: 7, stderr: "expected key = value", args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"consume", "--channel", "alpha", "--config", unparsableConfig(t)}
	}},
	{name: "consume without a token is authorization", want: 3, args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"consume", "--channel", "alpha", "--config", missingConfig(t)}
	}},
	{name: "consume with an invalid account is usage", want: 2, args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"consume", "--channel", "alpha", "--account", "-bad", "--config", missingConfig(t)}
	}},
	{name: "consume from a missing history store is coverage", want: 6, stderr: "history_unavailable", args: func(t *testing.T, _ *runner) []string {
		return []string{"consume", "--channel", "alpha", "--offset", "beginning", "--history", missingHistory(t)}
	}},
	{name: "consume with an invalid channel is usage", want: 2, stderr: "invalid channel login", args: fixedArgs("consume", "--channel", "bad name!")},
	{name: "consume over the channel cap is usage", want: 2, stderr: "too many selected channels for reader transport", args: fixedArgs("consume", "--channels", pinChannelList(101))},
	{name: "produce with an unknown flag is usage", want: 2, args: fixedArgs("produce", "--nope")},
	{name: "produce with an invalid account is usage", want: 2, args: fixedArgs("produce", "-t", "alpha", "-m", "hi", "--account", "-bad")},
	{name: "produce with an unparsable config is local storage", want: 7, args: func(t *testing.T, _ *runner) []string {
		return []string{"produce", "-t", "alpha", "-m", "hi", "--config", unparsableConfig(t)}
	}},
	{name: "produce without credentials is authorization", want: 3, args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"produce", "-t", "alpha", "-m", "hi", "--config", missingConfig(t)}
	}},

	{name: "record with an unknown flag is usage", want: 2, args: fixedArgs("record", "--nope")},
	{name: "record without a channel is usage", want: 2, args: fixedArgs("record")},
	{name: "record with an unparsable config is local storage", want: 7, stderr: "expected key = value", args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"record", "--channel", "alpha", "--history", filepath.Join(t.TempDir(), "h.db"), "--config", unparsableConfig(t)}
	}},
	{name: "record without a token is authorization", want: 3, args: func(t *testing.T, r *runner) []string {
		withoutCredentialStore(r)
		return []string{"record", "--channel", "alpha", "--history", filepath.Join(t.TempDir(), "h.db"), "--config", missingConfig(t)}
	}},
	{name: "record with an invalid channel is usage", want: 2, stderr: "invalid channel login", args: fixedArgs("record", "--channel", "bad name!")},
	{name: "record over the channel cap is usage", want: 2, stderr: "explicit channels, valid transport, positive retention and byte budget required", args: fixedArgs("record", "--channels", pinChannelList(101))},

	{name: "history without a subcommand is usage", want: 2, args: fixedArgs("history")},
	{name: "history with an unknown subcommand is usage", want: 2, args: fixedArgs("history", "nope")},
	{name: "history status of a missing store is coverage", want: 6, stderr: "history_unavailable", args: func(t *testing.T, _ *runner) []string {
		return []string{"history", "status", "--history", missingHistory(t)}
	}},
}

// The numbers are the published contract (PLAN.md §7, ADR 0007,
// docs/automation.md); a renumbered constant would silently break it.
func TestExitCodeValuesMatchContract(t *testing.T) {
	t.Parallel()
	contract := []exitCode{exitOK, exitInternal, exitUsage, exitAuth, exitUnavailable, exitRejected, exitCoverage, exitLocalIO, exitPartialBatch}
	for want, code := range contract {
		if int(code) != want {
			t.Errorf("exit code %d is %d, want %d", want, code, want)
		}
	}
}

// TestOutcomeExitPinsProducerCodes pins the exit status of every producer
// outcome; produce, chat --allow-send and the TUI sender rely on it.
func TestOutcomeExitPinsProducerCodes(t *testing.T) {
	t.Parallel()
	for outcome, want := range map[producer.Outcome]exitCode{
		producer.OutcomeSent: 0, producer.OutcomeUnconfirmed: 0, producer.OutcomeInvalid: 2,
		producer.OutcomeAuthFailed: 3, producer.OutcomeUnavailable: 4, producer.OutcomeRejected: 5,
		producer.OutcomeLocalFailure: 7, producer.Outcome(0): 1,
	} {
		if got := outcomeExit(outcome); got != want {
			t.Errorf("outcomeExit(%d) = %d, want %d", outcome, got, want)
		}
	}
}

type testLocalFailure bool

func (f testLocalFailure) Error() string      { return "local failure" }
func (f testLocalFailure) LocalFailure() bool { return bool(f) }

func TestClassifyDataErrorRecognizesLocalFailure(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		err  error
		want exitCode
	}{
		{name: "credential store", err: fmt.Errorf("reload: %w", auth.ErrCredentialStore), want: exitLocalIO},
		{name: "privatefs insecure", err: fmt.Errorf("dir: %w", privatefs.ErrInsecure), want: exitLocalIO},
		{name: "local failure true", err: testLocalFailure(true), want: exitLocalIO},
		{name: "local failure false", err: testLocalFailure(false), want: exitUnavailable},
	} {
		if got := classifyDataError(tt.err); got != tt.want {
			t.Errorf("%s: classifyDataError = %d, want %d", tt.name, got, tt.want)
		}
	}
	lockErr := runtimeauth.WithCredentialLock(context.Background(), paths.FromEnviron(nil), "k", func() error { return nil })
	if classifyDataError(lockErr) != exitLocalIO || producer.ClassifyAuthError(lockErr) != producer.OutcomeLocalFailure {
		t.Errorf("WithCredentialLock local error (%v) mapped to data=%d auth=%d", lockErr, classifyDataError(lockErr), producer.ClassifyAuthError(lockErr))
	}
	quotaDir := t.TempDir()
	openDir := filepath.Join(quotaDir, "send-quota")
	if err := os.Mkdir(openDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(openDir, 0o755); err != nil {
		t.Fatal(err)
	}
	quotaErr := sendquota.NewStore(quotaDir, nil).AcquireForRole(context.Background(), sendquota.Permit{Account: "u", Channel: "c", Role: sendquota.RoleNormal, Policy: sendquota.FailFast})
	if classifyDataError(quotaErr) != exitLocalIO || producer.ClassifyAuthError(quotaErr) != producer.OutcomeLocalFailure {
		t.Errorf("sendquota insecure error (%v) mapped to data=%d auth=%d", quotaErr, classifyDataError(quotaErr), producer.ClassifyAuthError(quotaErr))
	}
	openHistory := filepath.Join(t.TempDir(), "cursor")
	if err := os.WriteFile(openHistory, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(openHistory, 0o644); err != nil {
		t.Fatal(err)
	}
	historyErr := history.CheckFile(openHistory, true)
	if !errors.Is(historyErr, privatefs.ErrInsecure) {
		t.Errorf("history.CheckFile insecure error (%v) lost privatefs.ErrInsecure", historyErr)
	}
	if classifyDataError(historyErr) != exitLocalIO || producer.ClassifyAuthError(historyErr) != producer.OutcomeLocalFailure {
		t.Errorf("history.CheckFile insecure error (%v) mapped to data=%d auth=%d", historyErr, classifyDataError(historyErr), producer.ClassifyAuthError(historyErr))
	}
}

func TestRunContextExitCodesPerFailureClass(t *testing.T) {
	t.Parallel()
	for _, pin := range exitPins {
		t.Run(pin.name, func(t *testing.T) {
			r := newTestRunner(t)
			args := pin.args(t, r)
			var stdout, stderr bytes.Buffer

			code := r.RunContext(context.Background(), args, strings.NewReader(""), &stdout, &stderr)

			if code != pin.want {
				t.Fatalf("twi %s exited %d, want %d; stderr=%q", strings.Join(args, " "), code, pin.want, stderr.String())
			}
			if !strings.Contains(stderr.String(), pin.stderr) {
				t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), pin.stderr)
			}
		})
	}
}

func fixedArgs(args ...string) func(*testing.T, *runner) []string {
	return func(*testing.T, *runner) []string { return args }
}

// pinChannelList is a --channels value naming count distinct valid channels.
func pinChannelList(count int) string {
	channels := make([]string, count)
	for i := range channels {
		channels[i] = fmt.Sprintf("channel%d", i)
	}
	return strings.Join(channels, ",")
}

func missingConfig(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "missing.toml")
}

func unparsableConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("not a key value line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// missingHistory is a history path in a private directory with no database.
func missingHistory(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "missing.db")
}

func liveChatArgs(t *testing.T) []string {
	t.Helper()
	return []string{"chat", "--config", missingConfig(t), "--channel", "example"}
}

func withoutCredentialStore(r *runner) {
	r.newCredentialStore = func() (credentials.Store, error) { return nil, nil }
}

func withLiveToken(t *testing.T, r *runner, status auth.TokenValidationStatus) {
	t.Helper()
	withoutCredentialStore(r)
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:pin-token")
	fake := twitchtest.NewFakeTokenValidator()
	fake.SetDefault(auth.TokenValidationResult{Status: status, Identity: auth.TokenIdentity{Login: "viewer"}, Scopes: auth.RequiredChatScopes()}, nil)
	r.newLiveTokenValidator = func() auth.TokenValidator { return fake }
}

// refuseServiceChatOpens fails the test if EventSub chat opens its reader or
// a history recorder.
func refuseServiceChatOpens(t *testing.T, r *runner) {
	t.Helper()
	r.openReader = func(context.Context, ReaderRequest) (*chatservice.Service, error) {
		t.Error("EventSub chat opened its reader for a rejected channel selection")
		return nil, errors.New("reader opened")
	}
	r.openHistoryWriter = func(context.Context, string) (HistoryWriteStore, error) {
		t.Error("EventSub chat opened a history recorder for a rejected channel selection")
		return nil, errors.New("recorder opened")
	}
}

func withFailingTUI(r *runner) {
	r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error {
		return errors.New("terminal gone")
	}
}

func withLoginClient(r *runner) {
	setEnv(r, "TWI_TWITCH_CLIENT_ID=client-id", "TWI_TWITCH_CLIENT_SECRET=client-secret")
}

// deviceWaitFailure is a device flow whose consent wait fails.
type deviceWaitFailure struct{ deviceLoginStub }

func (*deviceWaitFailure) WaitDevice(context.Context, auth.LoginRequest, auth.DeviceChallenge) (auth.LoginResult, error) {
	return auth.LoginResult{}, errors.New("authorization_pending expired")
}
