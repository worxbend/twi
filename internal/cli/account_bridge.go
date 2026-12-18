package cli

import (
	"context"

	acct "github.com/worxbend/twi/internal/cli/account"
)

func accountHooks(r *runner) acct.Hooks {
	return acct.Hooks{
		Environ:           r.environ,
		Store:             r.credentialStore,
		Lock:              r.lockCredentials,
		ListAccounts:      r.listAccounts,
		Revoke:            r.tokenEndpoint,
		NewLoginFlow:      r.newLoginFlow,
		NewDeviceFlow:     r.newDeviceLoginFlow,
		NewLoginContext:   r.newLoginContext,
		NewCallbackWaiter: r.newLoginCallbackWaiter,
		OpenBrowser:       r.openLoginBrowser,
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
