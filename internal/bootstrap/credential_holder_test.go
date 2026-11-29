package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
)

// TestTransportFactoryUsesRefreshedCredentials is the regression this exists
// for. The factory used to close over a config.Config by value, so ctrl+r --
// the recovery key the UI names when chat drops -- rebuilt the client with the
// pre-refresh access token and the already-rotated refresh token, which Twitch
// had invalidated. The documented way out was the thing that made the session
// unrecoverable.
func TestTransportFactoryUsesRefreshedCredentials(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{
		Username:     "viewer",
		OAuthToken:   "oauth:stale",
		RefreshToken: "refresh-stale",
		ClientID:     "client-id",
		ClientSecret: "client-secret",
	}
	holder := credentials.NewHolder(cfg.Twitch.TokenCredentials().Credential(), nil)

	// A refresh lands mid-session, rotating both tokens.
	holder.ApplyRefresh(auth.RefreshResult{
		AccessToken:  secret.NewSecret("oauth:fresh"),
		RefreshToken: secret.NewSecret("refresh-fresh"),
	})

	// What a subsequent ctrl+r would build the replacement transport from.
	ircCfg := liveIRCConfig(cfg, holder, testState(t).liveIRCAuth(cfg, holder, debuglog.Logger{}, credentials.Resolution{}), debuglog.Logger{})
	if ircCfg.OAuthToken != "oauth:fresh" {
		t.Errorf("reconnect would use token %q, want the refreshed %q", ircCfg.OAuthToken, "oauth:fresh")
	}
	if ircCfg.RefreshOAuth == nil {
		t.Error("reconnect lost the ability to refresh")
	}
	if !slices.Contains(ircCfg.Secrets, secret.NewSecret("refresh-fresh")) {
		t.Error("reconnect would not redact the rotated refresh token")
	}
	if !slices.Contains(ircCfg.Secrets, secret.NewSecret("client-secret")) {
		t.Error("reconnect would not redact the client secret")
	}
}

// TestTransportRefreshCallbackUpdatesHolder closes the loop: the callback the
// transport invokes on a successful refresh is what makes the holder current.
func TestTransportRefreshCallbackUpdatesHolder(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{OAuthToken: "oauth:stale", RefreshToken: "refresh-stale"}
	holder := credentials.NewHolder(cfg.Twitch.TokenCredentials().Credential(), nil)

	ircCfg := liveIRCConfig(cfg, holder, testState(t).liveIRCAuth(cfg, holder, debuglog.Logger{}, credentials.Resolution{}), debuglog.Logger{})
	// Persisting fails here (no credential store), which must not stop the
	// in-memory update: the next reconnect reads the holder, not the disk.
	_ = ircCfg.OnOAuthRefresh(context.Background(), auth.RefreshResult{
		AccessToken:  secret.NewSecret("oauth:fresh"),
		RefreshToken: secret.NewSecret("refresh-fresh"),
	})

	if got := holder.Current().Access; got != "oauth:fresh" {
		t.Fatal("holder token is not the refreshed one after the refresh callback")
	}
	if got := liveIRCConfig(cfg, holder, testState(t).liveIRCAuth(cfg, holder, debuglog.Logger{}, credentials.Resolution{}), debuglog.Logger{}).OAuthToken; got != "oauth:fresh" {
		t.Fatalf("a later reconnect would use %q, want the refreshed token", got)
	}
}

// TestRotatedTokensAreRedactedFromDebugLog pins SEC-005. The debug logger
// learned its secrets once, at open, and the IRC transport took its own copy
// before any refresh. A mid-session refresh then minted tokens no copy knew
// about, so an error echoing the bare new token reached the log in clear.
// Failure messages name the leak but never print the log, which would hold the
// token.
func TestRotatedTokensAreRedactedFromDebugLog(t *testing.T) {
	t.Parallel()
	const rotatedAccess = "rotatedaccesstokenfixture"
	const rotatedRefresh = "rotatedrefreshtokenfixture"
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{OAuthToken: "oauth:startupaccessfixture", RefreshToken: "startuprefreshfixture"}
	var buf bytes.Buffer
	logger := debuglog.New(&buf, debuglog.Options{Enabled: true, Secrets: []secret.Secret{
		cfg.Twitch.OAuthToken,
		cfg.Twitch.RefreshToken,
	}})
	holder := credentials.NewHolder(cfg.Twitch.TokenCredentials().Credential(), logger)
	ircCfg := liveIRCConfig(cfg, holder, testState(t).liveIRCAuth(cfg, holder, logger, credentials.Resolution{}), logger)
	// irc.NewClient derives its logger like this, before any refresh happens.
	transportLogger := ircCfg.DebugLogger.WithSecrets(secret.NewSecret(ircCfg.OAuthToken))

	_ = ircCfg.OnOAuthRefresh(context.Background(), auth.RefreshResult{
		AccessToken:  secret.NewSecret("oauth:" + rotatedAccess),
		RefreshToken: secret.NewSecret(rotatedRefresh),
	})
	transportLogger.Log(context.Background(), "test.rotated_token",
		debuglog.Err("error", fmt.Errorf("login rejected %s; refresh %s", rotatedAccess, rotatedRefresh)))

	output := buf.String()
	if strings.Contains(output, rotatedAccess) {
		t.Error("debug log contains the rotated access token unredacted")
	}
	if strings.Contains(output, rotatedRefresh) {
		t.Error("debug log contains the rotated refresh token unredacted")
	}
}
