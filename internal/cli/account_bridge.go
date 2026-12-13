package cli

import (
	"context"
	"time"

	"github.com/worxbend/twi/internal/auth"
	acct "github.com/worxbend/twi/internal/cli/account"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
)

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
		NewCallbackWaiter: r.newLoginCallbackWaiter,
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
