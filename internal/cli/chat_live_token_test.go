package cli

import (
	"context"
	"errors"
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
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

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
	writeStoredCredentialFixture(t, r, auth.SavedCredential{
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

func TestLiveChatTokenValidationRedactsControlSplitSecrets(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Twitch.Username = "viewer"
	cfg.Twitch.OAuthToken = secret.NewSecret("oauth:secret-token")
	cfg.Twitch.ClientSecret = secret.NewSecret("client-secret")

	transient := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Err: errors.New("failed for sec\x1bret-token and client-\x1bsecret"),
	})
	_, warning, err := validateLiveChatToken(context.Background(), cfg, transient)
	if err != nil {
		t.Fatalf("transient validation returned err = %v, want warning", err)
	}
	assertOutputDoesNotContain(t, warning, "secret-token", "client-secret", "\x1b")

	malformed := twitchtest.NewFakeTokenValidator(twitchtest.FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{
			Status: auth.TokenValidationMalformed,
			Detail: "rejected sec\x1bret-token and access_\x1btoken=leaked-val",
		},
	})
	_, _, err = validateLiveChatToken(context.Background(), cfg, malformed)
	if err == nil {
		t.Fatal("malformed validation error = nil, want error")
	}
	assertOutputDoesNotContain(t, err.Error(), "secret-token", "leaked-val", "\x1b")
}
