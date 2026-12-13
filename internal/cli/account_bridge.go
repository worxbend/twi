package cli

import (
	"context"
	"io"
	"time"

	"github.com/worxbend/twi/internal/auth"
	acct "github.com/worxbend/twi/internal/cli/account"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
)

type loginOptions = acct.Options
type loginReporter = acct.Reporter

const defaultLoginRedirectURI = acct.DefaultRedirectURI

// loginCallbackWaiter is the localhost listener of one browser login.
type loginCallbackWaiter interface {
	Wait(context.Context) (auth.LoginCallback, error)
	Close() error
}

func accountHooks(r *runner) acct.Hooks {
	return acct.Hooks{
		Environ: r.environ,
		Store: func(name string) (credentials.Store, error) {
			return r.credentialStore(name)
		},
		Lock: func(ctx context.Context, store credentials.Store, action func() error) error {
			return r.lockCredentials(ctx, store, action)
		},
		ListAccounts: func(env paths.Env) ([]string, []error, error) {
			return r.listAccounts(env)
		},
		Revoke:        r.tokenEndpoint,
		NewLoginFlow:  func() auth.LoginFlow { return r.newLoginFlow() },
		NewDeviceFlow: func() auth.DeviceLoginFlow { return r.newDeviceLoginFlow() },
		NewLoginContext: func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
			return r.newLoginContext(ctx, d)
		},
		NewCallbackWaiter: func(redirectURI string, state secret.Secret) (credentials.CallbackWaiter, error) {
			return r.newLoginCallbackWaiter(redirectURI, state)
		},
		OpenBrowser: func(ctx context.Context, targetURL string) error {
			return r.openLoginBrowser(ctx, targetURL)
		},
	}
}

func accountIn(in invocation) acct.Invocation {
	return acct.Invocation{Args: in.args, Stdin: in.stdin, Stdout: in.stdout, Stderr: in.stderr}
}

func (r *runner) runLoginContext(ctx context.Context, in invocation) exitCode {
	return accountHooks(r).Login(ctx, accountIn(in))
}

func (r *runner) runLogout(ctx context.Context, in invocation) exitCode {
	return accountHooks(r).Logout(ctx, accountIn(in))
}

func (r *runner) runAccount(ctx context.Context, in invocation) exitCode {
	return accountHooks(r).Accounts(ctx, accountIn(in))
}

func (r *runner) runSetupContext(ctx context.Context, in invocation) exitCode {
	return accountHooks(r).Setup(ctx, accountIn(in))
}

func (r *runner) openBrowser(ctx context.Context, targetURL string) error {
	return acct.OpenBrowser(ctx, r.environ, r.browserExitGracePeriod, targetURL)
}

func (r *runner) deviceLoginAndSave(ctx context.Context, cfg config.Config, opts loginOptions, report *loginReporter) exitCode {
	return accountHooks(r).DeviceLogin(ctx, cfg, opts, report)
}

func (r *runner) loginSession(ctx context.Context, opts loginOptions, report *loginReporter, withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)) (credentials.LoginSession, bool) {
	h := accountHooks(r)
	h.NewLoginContext = withTimeout
	return h.LoginSession(ctx, opts, report)
}

func newLocalLoginCallbackWaiter(rawRedirectURI string, state secret.Secret) (loginCallbackWaiter, error) {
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
