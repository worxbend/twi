package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/livechat/livechattest"
	"github.com/worxbend/twi/internal/secret"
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

func TestLiveChatTokenValidationMissingScopeStopsBeforeClient(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")

	fakeValidator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:        auth.TokenValidationMissingScope,
			Identity:      auth.TokenIdentity{Login: "viewer"},
			Scopes:        []auth.Scope{auth.ScopeChatRead},
			MissingScopes: []auth.Scope{auth.ScopeChatEdit},
		},
	})
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return fakeValidator
	}
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		t.Fatal("newChatSource called after definitive token validation failure")
		return nil, nil
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 3 {
		t.Fatalf("Run returned %d, want 3; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"twitch OAuth token validation failed", "chat:edit", "twi doctor", "--mock"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:secret-token", "secret-token")
	if got := len(fakeValidator.Requests()); got != 1 {
		t.Fatalf("validator requests = %d, want 1", got)
	}
}

func TestLiveChatTokenValidationHintsWhenEnvTokenShadowsStoredCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:env-secret-token")
	writeStoredCredentialFixture(t, r, storage.CredentialRecord{
		UserID:       "42",
		Login:        "viewer",
		DisplayName:  "Viewer",
		ClientID:     "client-id",
		AccessToken:  secret.NewSecret("stored-access-token"),
		RefreshToken: secret.NewSecret("stored-refresh-secret"),
		TokenType:    "bearer",
		Scopes:       auth.RequiredChatScopes(),
		UpdatedAt:    time.Now(),
	})

	fakeValidator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status:        auth.TokenValidationMissingScope,
			Identity:      auth.TokenIdentity{Login: "viewer"},
			MissingScopes: []auth.Scope{auth.ScopeChatRead, auth.ScopeChatEdit},
		},
	})
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return fakeValidator
	}
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		t.Fatal("newChatSource called after definitive token validation failure")
		return nil, nil
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 3 {
		t.Fatalf("Run returned %d, want 3; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"missing required scopes", "Saved login credentials are present but were not used", "TWI_TWITCH_OAUTH_TOKEN", "TWITCH_ACCESS_TOKEN", "twitch_oauth_token"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	requests := fakeValidator.Requests()
	if len(requests) != 1 {
		t.Fatalf("validator requests = %d, want 1", len(requests))
	}
	if requests[0].OAuthToken != "oauth:env-secret-token" {
		t.Fatalf("validator token = %q, want env token", requests[0].OAuthToken)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "env-secret-token", "stored-access-token", "stored-refresh-secret")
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

func TestLiveChatTokenValidationTransientFailureWarnsAndContinues(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")

	fakeValidator := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Err: errors.New("temporary validator failure for oauth:secret-token client_secret=client-secret"),
	})
	r.newLiveTokenValidator = func() auth.TokenValidator {
		return fakeValidator
	}
	fakeClient := livechattest.NewFake(1)
	r.newChatSource = func(context.Context, config.Config, *credentials.Holder, debuglog.Logger, credentials.Resolution, livechat.Recorder) (livechat.Source, error) {
		return fakeClient, nil
	}
	r.runLiveChat = func(stdout io.Writer, _ config.Config, client livechat.Source, _ app.ClientOptions) error {
		if client != fakeClient {
			t.Fatalf("runLiveChat client = %#v, want fake", client)
		}
		_, err := stdout.Write([]byte("live shell started\n"))
		return err
	}

	run := runCLI(t, r, "chat", "--config", t.TempDir()+"/missing.toml", "--channel", "example")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stderr, "warning: Twitch OAuth token validation failed") || !strings.Contains(run.stderr, "continuing to IRC authentication") {
		t.Fatalf("stderr missing validation warning: %q", run.stderr)
	}
	if !strings.Contains(run.stdout, "live shell started") {
		t.Fatalf("stdout missing live shell output: %q", run.stdout)
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "oauth:secret-token", "secret-token", "client-secret")
}

func TestLiveChatEnvCredentialsIgnoreUnsupportedCredentialFileFallback(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_USERNAME=viewer")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:secret-token")
	r.installValidLiveTokenValidator(t, "viewer")

	r.newCredentialStore = func() (storage.CredentialStore, error) {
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
