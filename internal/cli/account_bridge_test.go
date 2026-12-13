package cli

import (
	"context"
	"io"
	"time"

	"github.com/worxbend/twi/internal/auth"
	acct "github.com/worxbend/twi/internal/cli/account"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
)

type loginOptions = acct.Options
type loginReporter = acct.Reporter

const defaultLoginRedirectURI = acct.DefaultRedirectURI

func (r *runner) deviceLoginAndSave(ctx context.Context, cfg config.Config, opts loginOptions, report *loginReporter) exitCode {
	return accountHooks(r).DeviceLogin(ctx, cfg, opts, report)
}

func (r *runner) loginSession(ctx context.Context, opts loginOptions, report *loginReporter, withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)) (credentials.LoginSession, bool) {
	h := accountHooks(r)
	h.NewLoginContext = withTimeout
	return h.LoginSession(ctx, opts, report)
}

func newLocalLoginCallbackWaiter(rawRedirectURI string, state secret.Secret) (credentials.CallbackWaiter, error) {
	waiter, err := acct.NewCallbackWaiter(rawRedirectURI, state)
	if err != nil {
		return nil, err
	}
	return waiter, nil
}

func parseLoginFlags(args []string, stdout, stderr io.Writer) (loginOptions, error) {
	return acct.ParseLoginFlags(args, stdout, stderr)
}

func printLoginSuccess(stdout io.Writer, result auth.LoginResult, redactor secret.Redactor, account string) {
	acct.PrintSuccess(stdout, result, redactor, account)
}

func printLoginError(stderr io.Writer, action string, err error, redactor secret.Redactor) {
	acct.PrintError(stderr, action, err, redactor)
}
