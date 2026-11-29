package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
)

// deviceLoginAndSave performs `twi login --device`. It shares the store,
// save and report steps with browser login, so both flows fail with the same
// exit codes and messages and log the same cli.login.* events.
func (r *runner) deviceLoginAndSave(parent context.Context, cfg config.Config, opts loginOptions, report *loginReporter) exitCode {
	request := auth.LoginRequest{ClientID: strings.TrimSpace(cfg.Twitch.ClientID), ClientSecret: secret.NewSecret(cfg.Twitch.ClientSecret), Scopes: loginCapabilityScopes(opts.capability)}
	if request.ClientID == "" {
		report.failure(parent, "config_invalid", "validate login config", errors.New("device login requires TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID"))
		return exitUsage
	}
	store, err := prepareLoginStore(r.credentialStore)
	if err != nil {
		report.failure(parent, "storage_failed", "prepare credential storage", err)
		return exitLocalIO
	}
	ctx, cancel := r.newLoginContext(parent, opts.timeout)
	defer cancel()
	flow := r.newDeviceLoginFlow()
	challenge, err := flow.BeginDevice(ctx, request)
	if err != nil {
		report.failure(ctx, "begin_failed", "start device login", err)
		return exitInternal
	}
	report.learn(challenge.DeviceCode, challenge.UserCode)
	report.event(ctx, "begin_succeeded", slog.Int("scope_count", len(request.Scopes)), slog.Time("expires_at", challenge.ExpiresAt))
	// This challenge is intentionally shown to the authorizing user. The private
	// device code and tokens never reach stdout or debug logging.
	if _, err := fmt.Fprintf(report.stdout, "Authorize Twitch at %s\nUser code: %s\nRequested scopes: %s\nWaiting for consent; tokens will be saved privately.\n", challenge.VerificationURI, challenge.UserCode.Reveal(), strings.Join(auth.ScopeValues(request.Scopes), ", ")); err != nil {
		fmt.Fprintln(report.stderr, "device login: cannot write authorization challenge")
		return exitLocalIO
	}
	result, err := flow.WaitDevice(ctx, request, challenge)
	if err != nil {
		report.failure(ctx, "complete_failed", "complete device login", err)
		return exitInternal
	}
	return saveLoginResult(ctx, store, result, request.ClientID, report)
}
