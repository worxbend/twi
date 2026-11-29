package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/storage"
)

func (r *runner) runAccount(ctx context.Context, in invocation) exitCode {
	args, stdout, stderr := in.args, in.stdout, in.stderr
	fail := func(err error) exitCode {
		fmt.Fprintln(stderr, config.RedactDisplayValue(err.Error()))
		return exitLocalIO
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "Usage: twi account list | show NAME | remove NAME\nSave credentials with: twi login --account NAME\nremove NAME is twi logout --account NAME: it revokes the token at Twitch, then deletes it")
		return exitOK
	}
	if len(args) == 1 && args[0] == "list" {
		names, err := storage.ListNamedAccounts(paths.FromEnviron(r.environ))
		if err != nil {
			return fail(err)
		}
		for _, name := range names {
			if _, err := fmt.Fprintln(stdout, name); err != nil {
				return exitLocalIO
			}
		}
		return exitOK
	}
	if len(args) != 2 || (args[0] != "show" && args[0] != "remove") {
		fmt.Fprintln(stderr, "Usage: twi account list | show NAME | remove NAME")
		return exitUsage
	}
	account := args[1]
	if err := validateAccount(account); err != nil {
		fmt.Fprintln(stderr, err)
		return exitUsage
	}
	if args[0] == "remove" {
		return r.logout(ctx, logoutOptions{account: account}, in)
	}
	store, err := r.credentialStore(account)
	if err != nil {
		return fail(err)
	}
	record, present, err := store.LoadCredentials(ctx)
	if err != nil {
		return fail(err)
	}
	if !present {
		return fail(errors.New("named account has no saved credentials"))
	}
	// Account inspection emits identity and granted capabilities, never secrets.
	if err := json.NewEncoder(stdout).Encode(struct {
		Name, Login, UserID, ClientID string
		Scopes                        []string
	}{Name: account, Login: record.Login, UserID: record.UserID, ClientID: record.ClientID, Scopes: accountScopes(record)}); err != nil {
		return exitLocalIO
	}
	return exitOK
}
func accountScopes(record storage.CredentialRecord) []string {
	scopes := make([]string, len(record.Scopes))
	for i, s := range record.Scopes {
		scopes[i] = string(s)
	}
	return scopes
}
