package account

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/worxbend/twi/internal/cli/parse"
	"io"
	"strings"

	"github.com/worxbend/twi/internal/auth"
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
	fs.StringVar(&opts.account, "account", "", "sign out this named account instead of the default one")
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
		fmt.Fprintln(in.Stderr, err)
		return exitUsage
	}
	return h.deleteSaved(ctx, opts, in)
}

// logoutOutcome is what revocation left: the exit status, and the sentence
// printed before the deletion notice.
type logoutOutcome struct {
	code   exitCode
	notice string
}

var localOnlyOutcome = logoutOutcome{code: exitOK, notice: "Did not revoke the token at Twitch (--local-only); it stays usable until it expires. "}

// logout revokes the saved credentials of opts.account, then deletes them.
// Revocation runs first so a failed delete leaves a dead token behind, not a
// live one; a failed revocation still deletes. Both run inside the store's
// credential lock. A config load, store open, lock or record load failure
// changes nothing.
func (h Hooks) deleteSaved(ctx context.Context, opts logoutOptions, in Invocation) exitCode {
	var configured config.TwitchConfig
	if !opts.localOnly {
		cfg, ok := parse.LoadSession(h.Environ, config.Overrides{ConfigPath: opts.configPath}, in.Stderr)
		if !ok {
			return exitInternal
		}
		configured = cfg.Twitch
	}
	store, err := h.Store(opts.account)
	if err == nil && store == nil {
		err = errors.New(storeUnavailable)
	}
	if err != nil {
		fmt.Fprintf(in.Stderr, "open credential store: %s\n", config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	var code exitCode
	err = h.Lock(ctx, store, func() error {
		code = h.revokeAndDelete(ctx, store, opts, configured, in)
		return nil
	})
	if err != nil {
		fmt.Fprintf(in.Stderr, "lock credential store: %s\n", config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	return code
}

// revokeAndDelete revokes the saved credentials, unless opts.localOnly, then
// deletes them. It runs inside the store's credential lock, so a refresh
// cannot rotate the tokens between the read and the delete.
func (h Hooks) revokeAndDelete(ctx context.Context, store credentials.Store, opts logoutOptions, configured config.TwitchConfig, in Invocation) exitCode {
	outcome := localOnlyOutcome
	if !opts.localOnly {
		var proceed bool
		if outcome, proceed = h.revokeSaved(ctx, store, opts, configured, in); !proceed {
			return outcome.code
		}
	}
	if err := store.DeleteCredentials(ctx); err != nil {
		fmt.Fprintf(in.Stderr, "delete credentials: %s\n", config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	fmt.Fprintf(in.Stdout, "%sDeleted the saved credentials of %s.\n", outcome.notice, opts.label())
	return outcome.code
}

// revokeSaved loads the saved record and revokes it. proceed is false when
// there is nothing to delete. A record that cannot be read (a too-open file,
// say) cannot be revoked, but is still deleted.
func (h Hooks) revokeSaved(ctx context.Context, store credentials.Store, opts logoutOptions, configured config.TwitchConfig, in Invocation) (logoutOutcome, bool) {
	record, present, err := store.LoadCredentials(ctx)
	if err != nil {
		warnNotRevoked(in.Stderr, "could not read the saved credentials to revoke them: "+config.RedactDisplayValue(err.Error()))
		return logoutOutcome{code: exitUnavailable}, true
	}
	if !present {
		fmt.Fprintf(in.Stdout, "No saved credentials for %s.\n", opts.label())
		return logoutOutcome{code: exitOK}, false
	}
	return h.revokeRecord(ctx, record, configured, in.Stderr), true
}

// revokeRecord ends record's grant at Twitch. The configured client secret
// goes with it (ADR 0010: a record never holds one), and the configured
// client ID stands in when the record lacks its own.
func (h Hooks) revokeRecord(ctx context.Context, record auth.SavedCredential, configured config.TwitchConfig, stderr io.Writer) logoutOutcome {
	credential := record.Credential()
	credential.Client.Secret = configured.ClientSecret
	if strings.TrimSpace(credential.Client.ID) == "" {
		credential.Client.ID = strings.TrimSpace(configured.ClientID)
	}
	revocation, err := h.Revoke.RevokeGrant(ctx, credential)
	if err != nil {
		warnNotRevoked(stderr, "could not revoke the saved Twitch token: "+credential.Redactor().RedactDisplay(err.Error()))
		return logoutOutcome{code: exitUnavailable}
	}
	if revocation == auth.GrantAlreadyInvalid {
		return logoutOutcome{code: exitOK, notice: "The saved Twitch token was already invalid. "}
	}
	return logoutOutcome{code: exitOK, notice: "Revoked the saved Twitch token. "}
}

// warnNotRevoked tells the user why the token may still work at Twitch, and
// how to end it there.
func warnNotRevoked(stderr io.Writer, reason string) {
	fmt.Fprintf(stderr, "warning: %s. The token stays usable until it expires or you disconnect the app at %s.\n", reason, twitchConnectionsURL)
}
