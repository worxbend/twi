package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/secret"
)

// loginReporter writes one login's debug events and user-facing messages;
// it is the credentials.LoginEvents of both flows. account is the selected
// --account, named in the success summary.
//
// The redactor starts with the secrets already in the config and is
// extended as the login learns more of them, so every message printed or
// logged from here on redacts everything known at that point.
type loginReporter struct {
	stdout, stderr io.Writer
	logger         debuglog.Logger
	redactor       secret.Redactor
	flow           string
	account        string
}

// Learn registers secrets the login has just obtained with both the debug
// logger and the redactor.
func (l *loginReporter) Learn(secrets ...secret.Secret) {
	l.logger.AddSecrets(secrets...)
	l.redactor = l.redactor.With(secrets...)
}

// Reached logs a step that succeeded as its cli.login.* event.
func (l *loginReporter) Reached(ctx context.Context, e credentials.LoginEvent) {
	switch e.Step {
	case credentials.StepBegin:
		l.event(ctx, "begin_succeeded",
			slog.Int("scope_count", len(e.Scopes)),
			slog.Time("expires_at", e.ExpiresAt),
		)
	case credentials.StepOpenBrowser:
		l.event(ctx, "browser_opened")
	case credentials.StepAwaitCallback:
		l.event(ctx, "callback_received",
			slog.Bool("has_code", e.Callback.Code.Present()),
			slog.Bool("state_present", e.Callback.State.Present()),
		)
	case credentials.StepComplete:
		l.event(ctx, "complete_succeeded",
			slog.String("login", e.Result.Identity.Login),
			slog.Int("scope_count", len(e.Result.Scopes)),
			slog.Bool("refresh_available", e.Result.Tokens.RefreshAvailable()),
		)
	case credentials.StepSave:
		l.event(ctx, "save_succeeded")
	}
}

// Prompt tells the user how to authorize. A browser prompt is advisory, so
// its write errors are ignored; a device prompt carries the user code, so a
// failed write stops the login.
func (l *loginReporter) Prompt(p credentials.LoginPrompt) error {
	scopes := strings.Join(auth.ScopeValues(p.Scopes), ", ")
	if l.flow != "device" {
		fmt.Fprintf(l.stdout, "Starting Twitch OAuth login for scopes: %s\n", scopes)
		fmt.Fprintln(l.stdout, "A browser window will open. Approve the requested scopes, then return to this terminal.")
		fmt.Fprintln(l.stdout, "Tokens will be validated, saved privately, and never printed.")
		return nil
	}
	// This challenge is intentionally shown to the authorizing user. The private
	// device code and tokens never reach stdout or debug logging.
	_, err := fmt.Fprintf(l.stdout,
		"Authorize Twitch at %s\nUser code: %s\nRequested scopes: %s\nWaiting for consent; tokens will be saved privately.\n",
		p.Device.VerificationURI,
		p.Device.UserCode.Reveal(),
		scopes,
	)
	return err
}

// finish reports how a login run ended: the success summary, or the failed
// step's error. It returns the exit code.
func (l *loginReporter) finish(ctx context.Context, result auth.LoginResult, err error) exitCode {
	if err != nil {
		return l.failed(ctx, err)
	}
	printLoginSuccess(l.stdout, result, l.redactor, l.account)
	l.event(ctx, "complete", slog.Bool("dry_run", false))
	return exitOK
}

// failed reports the step err names and returns its exit code.
func (l *loginReporter) failed(ctx context.Context, err error) exitCode {
	var failure *credentials.LoginError
	if !errors.As(err, &failure) {
		failure = &credentials.LoginError{Err: err}
	}
	if failure.Step == credentials.StepPrompt {
		fmt.Fprintln(l.stderr, "device login: cannot write authorization challenge")
		return exitLocalIO
	}
	mapped := loginFailureOf(failure.Step, l.flow == "device")
	l.failure(ctx, mapped.event, mapped.action, failure.Err)
	return mapped.code
}

// loginFailure is how the cli reports a failed login step: its debug event,
// the action its stderr line names, and the exit code.
type loginFailure struct {
	event, action string
	code          exitCode
}

func loginFailureOf(step credentials.LoginStep, device bool) loginFailure {
	switch step {
	case credentials.StepBegin:
		return loginFailure{event: "begin_failed", action: flowAction("start", device), code: exitInternal}
	case credentials.StepPrepareCallback:
		return loginFailure{event: "callback_unavailable", action: "prepare login callback", code: exitUsage}
	case credentials.StepOpenBrowser:
		return loginFailure{event: "browser_failed", action: "open browser", code: exitInternal}
	case credentials.StepAwaitCallback:
		return loginFailure{event: "callback_failed", action: "wait for OAuth callback", code: exitInternal}
	case credentials.StepComplete:
		return loginFailure{event: "complete_failed", action: flowAction("complete", device), code: exitInternal}
	case credentials.StepSave:
		return loginFailure{event: "save_failed", action: "save credentials", code: exitLocalIO}
	default:
		return loginFailure{event: "failed", action: "login", code: exitInternal}
	}
}

// flowAction names a flow step in stderr: "start login" or "start device login".
func flowAction(verb string, device bool) string {
	if device {
		return verb + " device login"
	}
	return verb + " login"
}

// event logs the login step as cli.login.<step>, tagged with the flow.
func (l *loginReporter) event(ctx context.Context, step string, attrs ...slog.Attr) {
	l.logger.Log(ctx, "cli.login."+step, append([]slog.Attr{slog.String("flow", l.flow)}, attrs...)...)
}

// failure performs the pair every failure path does -- log the failed step
// to the debug log, then print the redacted error -- with the secrets known
// at that point.
func (l *loginReporter) failure(ctx context.Context, step, action string, err error) {
	l.event(ctx, step, slog.String("error", l.redactor.Redact(err.Error())))
	printLoginError(l.stderr, action, err, l.redactor)
}
