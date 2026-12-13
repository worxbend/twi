package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

func TestLiveChatMissingCredentialsAreActionableAndRedacted(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=")

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 3 {
		t.Fatalf("Run returned %d, want 3; stderr=%q", run.code, run.stderr)
	}
	// A username is no longer required: the IRC login is derived from the
	// token, so only the token itself can be missing.
	for _, want := range []string{"chat:read", "chat:edit", "--mock"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	if strings.Contains(run.stderr, "oauth:secret-token") {
		t.Fatalf("stderr leaked token: %q", run.stderr)
	}
}

func TestLiveChatConfiguredStartsClient(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")
	r.installValidLiveTokenValidator(t, "viewer")

	var gotChannels []string
	fake := livechattest.NewFake(1)
	r.newChatSource = func(_ context.Context, cfg config.Config, _ *credentials.Holder, _ debuglog.Logger, _ credentials.Resolution, _ livechat.Recorder) (livechat.Source, error) {
		gotChannels = append([]string(nil), cfg.Chat.DefaultChannels...)
		return fake, nil
	}
	r.runLiveChat = func(stdout io.Writer, cfg config.Config, client livechat.Source, opts app.ClientOptions) error {
		if client != fake {
			t.Fatalf("runLiveChat client = %#v, want fake", client)
		}
		_, err := stdout.Write([]byte("live shell started\n"))
		return err
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if strings.Contains(run.stderr, "oauth:secret-token") {
		t.Fatalf("stderr leaked token: %q", run.stderr)
	}
	if got, want := strings.Join(gotChannels, ","), "example"; got != want {
		t.Fatalf("factory channels = %q, want %q", got, want)
	}
	if !strings.Contains(run.stdout, "live shell started") {
		t.Fatalf("stdout missing live shell output: %q", run.stdout)
	}
}

func TestLiveChatUsesTokenLoginWhenConfiguredUsernameDisagrees(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	// The account the token belongs to is the only login Twitch IRC will
	// accept, so a stale twitch_username must not block the connection - twi
	// connects as the token's owner and warns about the stale setting.
	setEnv(r, "TWI_TWITCH_USERNAME=worxbend")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")

	fakeValidator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationWrongUser,
			Identity: auth.TokenIdentity{Login: "recursive_escalator"},
			Scopes:   []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
			Detail:   `OAuth token belongs to Twitch user "recursive_escalator", not configured username "worxbend"`,
		},
	})
	r.newLiveTokenValidator = func() auth.TokenValidator { return fakeValidator }

	var connectedAs string
	r.newChatSource = func(_ context.Context, cfg config.Config, _ *credentials.Holder, _ debuglog.Logger, _ credentials.Resolution, _ livechat.Recorder) (livechat.Source, error) {
		connectedAs = cfg.Twitch.Username
		return livechattest.NewFake(1), nil
	}
	r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return nil }

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "someoneelse")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if connectedAs != "recursive_escalator" {
		t.Fatalf("connected as %q, want the token's own login", connectedAs)
	}
	for _, want := range []string{"warning:", "worxbend", "recursive_escalator"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:secret-token", "secret-token")
}

func TestLiveChatDerivesUsernameWhenNoneConfigured(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	// With no twitch_username at all, the token alone is enough to start.
	setEnv(r, "TWI_TWITCH_USERNAME=")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")

	fakeValidator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:   auth.TokenValidationValid,
			Identity: auth.TokenIdentity{Login: "recursive_escalator"},
			Scopes:   []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		},
	})
	r.newLiveTokenValidator = func() auth.TokenValidator { return fakeValidator }

	var connectedAs string
	r.newChatSource = func(_ context.Context, cfg config.Config, _ *credentials.Holder, _ debuglog.Logger, _ credentials.Resolution, _ livechat.Recorder) (livechat.Source, error) {
		connectedAs = cfg.Twitch.Username
		return livechattest.NewFake(1), nil
	}
	r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return nil }

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if connectedAs != "recursive_escalator" {
		t.Fatalf("connected as %q, want the login derived from the token", connectedAs)
	}
	// Nothing disagreed, so there is nothing to warn about.
	if strings.Contains(run.stderr, "warning: configured twitch_username") {
		t.Fatalf("unexpected stale-username warning: %q", run.stderr)
	}
}

func TestLiveChatMissingScopesStillBlockStartup(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	// Scopes are a real blocker even though the username no longer is.
	setEnv(r, "TWI_TWITCH_USERNAME=worxbend")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")

	fakeValidator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:        auth.TokenValidationWrongUser,
			Identity:      auth.TokenIdentity{Login: "other_viewer"},
			Scopes:        []auth.Scope{auth.ScopeChatRead},
			MissingScopes: []auth.Scope{auth.ScopeChatEdit},
		},
	})
	r.newLiveTokenValidator = func() auth.TokenValidator { return fakeValidator }
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		t.Fatal("newChatSource called despite missing required scopes")
		return nil, nil
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 3 {
		t.Fatalf("Run returned %d, want 3; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stderr, "missing required scopes") {
		t.Fatalf("stderr missing scope failure: %q", run.stderr)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:secret-token", "secret-token")
}

func TestLiveChatEnvCredentialsIgnoreUnsupportedCredentialFileFallback(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")
	r.installValidLiveTokenValidator(t, "viewer")

	r.newCredentialStore = func() (credentials.Store, error) {
		return nil, fmt.Errorf("%w: credential-file fallback is disabled on non-Unix builds; use env/config; oauth:stored-secret", storage.ErrUnsupportedCredentialFilePlatform)
	}
	fake := livechattest.NewFake(1)
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		return fake, nil
	}
	r.runLiveChat = func(stdout io.Writer, _ config.Config, client livechat.Source, _ app.ClientOptions) error {
		if client != fake {
			t.Fatalf("runLiveChat client = %#v, want fake", client)
		}
		_, err := stdout.Write([]byte("live shell started\n"))
		return err
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "live shell started") {
		t.Fatalf("stdout missing live shell output: %q", run.stdout)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:secret-token", "secret-token", "stored-secret")
}

func TestLiveChatConfiguredStartsClientWithMultipleChannels(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")
	r.installValidLiveTokenValidator(t, "viewer")

	var gotFactoryChannels []string
	var gotRunChannels []string
	fake := livechattest.NewFake(1)
	r.newChatSource = func(_ context.Context, cfg config.Config, _ *credentials.Holder, _ debuglog.Logger, _ credentials.Resolution, _ livechat.Recorder) (livechat.Source, error) {
		gotFactoryChannels = append([]string(nil), cfg.Chat.DefaultChannels...)
		return fake, nil
	}
	r.runLiveChat = func(_ io.Writer, cfg config.Config, client livechat.Source, _ app.ClientOptions) error {
		if client != fake {
			t.Fatalf("runLiveChat client = %#v, want fake", client)
		}
		gotRunChannels = append([]string(nil), cfg.Chat.DefaultChannels...)
		return nil
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "alpha", "--channel", "#Beta")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if strings.Contains(run.stderr, "currently supports one channel") {
		t.Fatalf("stderr rejected multi-channel live mode: %q", run.stderr)
	}
	if got, want := strings.Join(gotFactoryChannels, ","), "alpha,Beta"; got != want {
		t.Fatalf("factory channels = %q, want %q", got, want)
	}
	if got, want := strings.Join(gotRunChannels, ","), "alpha,Beta"; got != want {
		t.Fatalf("run channels = %q, want %q", got, want)
	}
}

// TestLiveChatStartAndRunErrorsAreRedacted pins T-199: the IRC chat prints the
// source-start and terminal UI errors through config.RedactDisplayValue, so a
// credential pair in any error text never reaches stderr.
func TestLiveChatStartAndRunErrorsAreRedacted(t *testing.T) {
	t.Parallel()
	leak := errors.New("dial failed; access_token=leaked-value")
	cases := []struct {
		name   string
		prefix string
		wire   func(r *runner)
	}{
		{name: "chat source start", prefix: "start Twitch IRC chat: ", wire: func(r *runner) {
			r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
				return nil, leak
			}
		}},
		{name: "terminal UI", prefix: "live chat: ", wire: func(r *runner) {
			r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
				return livechattest.NewFake(1), nil
			}
			r.runLiveChat = func(io.Writer, config.Config, livechat.Source, app.ClientOptions) error { return leak }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newTestRunner(t)
			withLiveToken(t, r, auth.TokenValidationValid)
			tc.wire(r)

			run := runCLI(t, r, liveChatArgs(t)...)

			if run.code != 1 {
				t.Fatalf("Run returned %d, want 1; stderr=%q", run.code, run.stderr)
			}
			if !strings.Contains(run.stderr, tc.prefix+"[redacted]") {
				t.Fatalf("stderr = %q, want %q", run.stderr, tc.prefix+"[redacted]")
			}
			assertOutputDoesNotContain(t, run.stderr, "leaked-value")
		})
	}
}

func TestLiveChatStderrRedactsControlSplitConfiguredSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	withLiveToken(t, r, auth.TokenValidationValid)
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		return nil, errors.New("dial failed for pin-\x1btoken")
	}

	run := runCLI(t, r, liveChatArgs(t)...)

	if run.code != 1 {
		t.Fatalf("Run returned %d, want 1; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stderr, "<redacted>") {
		t.Fatalf("stderr = %q, want redaction marker", run.stderr)
	}
	assertOutputDoesNotContain(t, run.stderr, "pin-token", "\x1b")
}
