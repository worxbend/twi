package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

// deviceLogin is one `twi login --device` run: the loaded config, the parsed
// flags and the debug logger runLoginContext opened.
type deviceLogin struct {
	cfg    config.Config
	opts   loginOptions
	logger debuglog.Logger
}

func (r *runner) deviceLoginAndSave(parent context.Context, login deviceLogin, stdout, stderr io.Writer) exitCode {
	request := auth.LoginRequest{ClientID: strings.TrimSpace(login.cfg.Twitch.ClientID), ClientSecret: secret.NewSecret(login.cfg.Twitch.ClientSecret), Scopes: loginCapabilityScopes(login.opts.capability)}
	if request.ClientID == "" {
		fmt.Fprintln(stderr, "device login requires TWITCH_CLIENT_ID")
		return exitUsage
	}
	logger, redactor := login.logger, request.Redactor()
	// fail logs the failed step, then prints the error redacted with every
	// secret the flow has learned so far.
	fail := func(event, action string, err error, code exitCode) exitCode {
		logger.Log(context.Background(), "cli.login.device."+event, slog.String("error", redactor.Redact(err.Error())))
		printLoginError(stderr, action, err, redactor)
		return code
	}
	store, err := r.credentialStore()
	if err != nil {
		return fail("storage_failed", "prepare credential storage", err, exitLocalIO)
	}
	if store == nil {
		fmt.Fprintln(stderr, "device login: private credential storage unavailable")
		return exitLocalIO
	}
	ctx, cancel := context.WithTimeout(parent, login.opts.timeout)
	defer cancel()
	flow := r.newDeviceLoginFlow()
	challenge, err := flow.BeginDevice(ctx, request)
	if err != nil {
		return fail("begin_failed", "start device login", err, exitInternal)
	}
	logger, redactor = logger.WithSecrets(challenge.DeviceCode, challenge.UserCode), redactor.With(challenge.DeviceCode, challenge.UserCode)
	logger.Log(context.Background(), "cli.login.device.begin_succeeded", slog.Int("scope_count", len(request.Scopes)), slog.Time("expires_at", challenge.ExpiresAt))
	// This challenge is intentionally shown to the authorizing user. The private
	// device code and tokens never reach stdout or debug logging.
	if _, err := fmt.Fprintf(stdout, "Authorize Twitch at %s\nUser code: %s\nRequested scopes: %s\nWaiting for consent; tokens will be saved privately.\n", challenge.VerificationURI, challenge.UserCode.Reveal(), strings.Join(auth.ScopeValues(request.Scopes), ", ")); err != nil {
		fmt.Fprintln(stderr, "device login: cannot write authorization challenge")
		return exitLocalIO
	}
	result, err := flow.WaitDevice(ctx, request, challenge)
	if err != nil {
		return fail("wait_failed", "complete device login", err, exitInternal)
	}
	logger, redactor = logger.WithSecrets(result.Tokens.AccessToken, result.Tokens.RefreshToken), redactor.With(result.Tokens.AccessToken, result.Tokens.RefreshToken)
	logger.Log(context.Background(), "cli.login.device.wait_succeeded", slog.String("login", result.Identity.Login), slog.Int("scope_count", len(result.Scopes)))
	if err := store.SaveCredentials(ctx, storage.CredentialRecordFromLoginResult(result, request.ClientID, time.Now().UTC())); err != nil {
		return fail("save_failed", "save device credentials", err, exitLocalIO)
	}
	logger.Log(context.Background(), "cli.login.device.save_succeeded")
	printLoginSuccess(stdout, result, redactor, r.account)
	return exitOK
}
