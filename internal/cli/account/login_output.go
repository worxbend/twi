package account

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
)

// printLoginDryRun describes the browser login a real run would start. A
// redirect URI the callback listener would refuse is shown with the reason;
// the dry run still succeeds.
func printLoginDryRun(stdout io.Writer, cfg config.Config, redirectURI string, timeout time.Duration, capability string) {
	redactor := parse.TwitchRedactor(cfg)

	fmt.Fprintln(stdout, "Twitch OAuth login dry run")
	fmt.Fprintf(stdout, "Requested scopes: %s\n", strings.Join(auth.ScopeValues(loginCapabilityScopes(capability)), ", "))
	shown := redactor.RedactDisplay(redirectURI)
	if _, err := validateLocalLoginRedirectURI(redirectURI); err != nil {
		shown += " (invalid: " + redactor.RedactDisplay(err.Error()) + ")"
	}
	fmt.Fprintf(stdout, "Redirect URI: %s\n", shown)
	fmt.Fprintf(stdout, "Timeout: %s\n", timeout)
	fmt.Fprintf(stdout, "Client ID: %s\n", presentMissing(strings.TrimSpace(cfg.Twitch.ClientID) != ""))
	fmt.Fprintf(stdout, "Client secret: %s\n", presentMissing(cfg.Twitch.ClientSecret.Present()))
	fmt.Fprintln(stdout, "Real login opens a browser and waits for a localhost callback.")
	fmt.Fprintln(stdout, "On supported Unix platforms, tokens are validated, saved privately, and never printed.")
	fmt.Fprintln(stdout, "For live chat, saved credentials are used when environment variables or flat config credentials are empty.")
}

func presentMissing(present bool) string {
	if !present {
		return "missing"
	}
	return "present"
}

func PrintSuccess(stdout io.Writer, result auth.LoginResult, redactor secret.Redactor, account string) {
	login := strings.TrimSpace(result.Identity.Login)
	if login == "" {
		login = strings.TrimSpace(result.Identity.DisplayName)
	}
	if login == "" {
		login = "unknown"
	}
	fmt.Fprintf(stdout, "Login succeeded for Twitch user: %s\n", redactor.RedactDisplay(login))
	fmt.Fprintf(stdout, "Granted scopes: %s\n", redactor.RedactDisplay(strings.Join(auth.ScopeValues(result.Scopes), ", ")))
	if result.Tokens.RefreshAvailable() {
		fmt.Fprintln(stdout, "Refresh token: received")
	} else {
		fmt.Fprintln(stdout, "Refresh token: not returned")
	}
	fmt.Fprintln(stdout, "Credentials saved to the private credential store.")
	if account != "" {
		fmt.Fprintf(stdout, "Select these credentials with --account %s.\n", account)
	} else {
		fmt.Fprintln(stdout, "Environment variables and flat config credentials still take precedence when present.")
	}
}

func PrintError(stderr io.Writer, action string, err error, redactor secret.Redactor) {
	switch {
	case errors.Is(err, context.Canceled):
		fmt.Fprintf(stderr, "%s: login canceled\n", action)
	case errors.Is(err, context.DeadlineExceeded):
		fmt.Fprintf(stderr, "%s: login timed out\n", action)
	default:
		fmt.Fprintf(stderr, "%s: %s\n", action, redactor.RedactDisplay(err.Error()))
	}
}
