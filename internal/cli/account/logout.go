package account

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
)

// twitchConnectionsURL is where a user disconnects twi's Twitch app, which
// ends every grant twi holds when revocation could not.
const twitchConnectionsURL = "https://www.twitch.tv/settings/connections"

const logoutUsage = `Usage:
  twi logout [--account NAME] [--local-only] [--config path]

Revokes the saved Twitch token at Twitch, then deletes the saved credentials
of the default account, or of --account NAME. An expired access token says
nothing about the refresh token, so twi then redeems the refresh token once
(with the configured client secret, if any) and revokes the fresh token.

If Twitch cannot be reached or refuses, the saved credentials are still
deleted, twi exits 4, and a warning says the token stays usable until it
expires or you disconnect the app at
` + twitchConnectionsURL + `.
Saved credentials that cannot be read are deleted the same way.

--local-only deletes without reading the config or contacting Twitch. Tokens
set in the environment or in config.toml are not touched. No token is ever
printed.

Exit status: 0 revoked (or already invalid, or nothing saved) and deleted;
4 deleted, but the revocation was not confirmed; 7 the credential store could
not be opened, locked or deleted from; 1 the config cannot be loaded; 2 usage.

Flags:
`

// logoutOptions is the parsed command line of `twi logout`.
type logoutOptions struct {
	account    string
	configPath string
	localOnly  bool
}

// label names the signed-out account in messages.
func (o logoutOptions) label() string {
	if o.account == "" {
		return "the default account"
	}
	return "account " + o.account
}

// parseLogoutFlags parses the `twi logout` command line. A non-nil error has
// already been reported: parse.ErrHelp after help, any other after a usage error.
func parseLogoutFlags(args []string, stdout, stderr io.Writer) (opts logoutOptions, err error) {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	parse.AddConfig(fs, &opts.configPath)
	fs.StringVar(&opts.account, "account", "", "sign out the account `name` instead of the default one")
	fs.BoolVar(&opts.localOnly, "local-only", false, "delete the saved credentials without revoking them at Twitch")
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), logoutUsage)
		fs.PrintDefaults()
	}
	if err := parse.Flags(fs, args, stdout, stderr); err != nil {
		return opts, err
	}
	if parse.RejectArgs(fs, "logout", stderr) {
		return opts, parse.ErrUsage
	}
	return opts, nil
}

func (h Hooks) Logout(ctx context.Context, in Invocation) exitCode {
	opts, err := parseLogoutFlags(in.Args, in.Stdout, in.Stderr)
	if err != nil {
		return parse.Exit(err)
	}
	if err := parse.ValidateAccount(opts.account); err != nil {
		fmt.Fprintln(in.Stderr, parse.RedactErrorText(err.Error()))
		return exitUsage
	}
	return h.deleteSaved(ctx, opts, in)
}

// deleteSaved signs opts.account out. A config or store failure happens
// before any revoke, so it changes nothing.
func (h Hooks) deleteSaved(ctx context.Context, opts logoutOptions, in Invocation) exitCode {
	signOut, code := h.openSignOut(opts, in.Stderr)
	if code != exitOK {
		return code
	}
	var removal credentials.Removal
	var err error
	if opts.localOnly {
		removal, err = signOut.Forget(ctx)
	} else {
		removal, err = signOut.Run(ctx)
	}
	return presentSignOut(removal, err, opts, in)
}

// openSignOut loads the configured app, unless --local-only, and opens the
// store. The configured client ID and secret are what a record without its
// own client ID is revoked with.
func (h Hooks) openSignOut(opts logoutOptions, stderr io.Writer) (credentials.SignOut, exitCode) {
	var client auth.ClientApp
	if !opts.localOnly {
		cfg, ok := parse.LoadSession(h.Environ, config.Overrides{ConfigPath: opts.configPath}, stderr)
		if !ok {
			return credentials.SignOut{}, exitInternal
		}
		client = auth.ClientApp{ID: cfg.Twitch.ClientID, Secret: cfg.Twitch.ClientSecret}
	}
	store, err := h.Store(opts.account)
	if err == nil && store == nil {
		err = errors.New(storeUnavailable)
	}
	if err != nil {
		fmt.Fprintf(stderr, "open credential store: %s\n", parse.RedactErrorText(err.Error()))
		return credentials.SignOut{}, exitLocalIO
	}
	return credentials.SignOut{
		Store:  store,
		Client: client,
		Revoke: h.Revoke,
		Lock: func(ctx context.Context, action func() error) error {
			return h.Lock(ctx, store, action)
		},
	}, exitOK
}

func presentSignOut(removal credentials.Removal, err error, opts logoutOptions, in Invocation) exitCode {
	switch removal.Kind {
	case credentials.RemovalUnreadable:
		// A read error names no credential, so pattern and control redaction is enough.
		reason := "could not read the saved credentials to revoke them: " + parse.RedactErrorText(removal.Err.Error())
		warnNotRevoked(in.Stderr, reason)
	case credentials.RemovalUnconfirmed:
		// A revoke refusal can echo the token just sent.
		reason := "could not revoke the saved Twitch token: " + config.RedactDisplayValue(removal.Redactor.RedactDisplay(removal.Err.Error()))
		warnNotRevoked(in.Stderr, reason)
	}
	if deleteErr, ok := errors.AsType[*credentials.DeleteError](err); ok {
		fmt.Fprintf(in.Stderr, "delete credentials: %s\n", parse.RedactErrorText(deleteErr.Err.Error()))
		return exitLocalIO
	}
	if err != nil {
		fmt.Fprintf(in.Stderr, "lock credential store: %s\n", parse.RedactErrorText(err.Error()))
		return exitLocalIO
	}
	if removal.Kind == credentials.RemovalNothingSaved {
		fmt.Fprintf(in.Stdout, "No saved credentials for %s.\n", opts.label())
		return exitOK
	}
	fmt.Fprintf(in.Stdout, "%sDeleted the saved credentials of %s.\n", signOutNotice(removal.Kind), opts.label())
	if removal.Kind == credentials.RemovalUnreadable || removal.Kind == credentials.RemovalUnconfirmed {
		return exitUnavailable
	}
	return exitOK
}

func signOutNotice(kind credentials.RemovalKind) string {
	switch kind {
	case credentials.RemovalRevoked:
		return "Revoked the saved Twitch token. "
	case credentials.RemovalAlreadyInvalid:
		return "The saved Twitch token was already invalid. "
	case credentials.RemovalForgotten:
		return "Did not revoke the token at Twitch (--local-only); it stays usable until it expires. "
	default:
		return ""
	}
}

// warnNotRevoked tells the user why the token may still work at Twitch, and
// how to end it there.
func warnNotRevoked(stderr io.Writer, reason string) {
	fmt.Fprintf(stderr,
		"warning: %s. The token stays usable until it expires or you disconnect the app at %s.\n",
		reason, twitchConnectionsURL)
}
