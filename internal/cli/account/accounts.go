package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/paths"
)

func (h Hooks) Accounts(ctx context.Context, in Invocation) exitCode {
	args, stdout, stderr := in.Args, in.Stdout, in.Stderr
	fail := func(err error) exitCode {
		fmt.Fprintln(stderr, parse.RedactErrorText(err.Error()))
		return exitLocalIO
	}
	// --help or -h after account, or after a verb whose remaining arguments
	// fit its arity, asks for this help, so `account remove NAME --help`
	// removes nothing.
	if isAccountHelp(args) {
		fmt.Fprintln(stdout, "Usage: twi account list | show NAME | remove NAME\nSave credentials with: twi login --account NAME\nremove NAME is twi logout --account NAME: it revokes the token at Twitch, then deletes it")
		return exitOK
	}
	if len(args) == 1 && args[0] == "list" {
		names, skipped, err := h.ListAccounts(paths.FromEnviron(h.Environ))
		if err != nil {
			return fail(err)
		}
		for _, entry := range skipped {
			fmt.Fprintln(stderr, "warning: skipped "+parse.RedactErrorText(entry.Error()))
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
	if err := parse.ValidateAccount(account); err != nil {
		fmt.Fprintln(stderr, parse.RedactErrorText(err.Error()))
		return exitUsage
	}
	if args[0] == "remove" {
		return h.deleteSaved(ctx, logoutOptions{account: account}, in)
	}
	store, err := h.Store(account)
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
	view := accountView{Name: account, Login: record.Login, UserID: record.UserID, ClientID: record.ClientID, Scopes: auth.ScopeValues(record.Scopes)}
	if err := json.NewEncoder(stdout).Encode(view); err != nil {
		return exitLocalIO
	}
	return exitOK
}

func isAccountHelp(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if parse.IsHelp(args[0]) {
		return true
	}
	maxPositional := 0
	switch args[0] {
	case "list":
		maxPositional = 0
	case "show", "remove":
		maxPositional = 1
	default:
		return false
	}
	hasHelp := false
	positional := 0
	for _, arg := range args[1:] {
		if parse.IsHelp(arg) {
			hasHelp = true
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return false
		}
		positional++
		if positional > maxPositional {
			return false
		}
	}
	return hasHelp
}

// accountView is the JSON object twi account show prints: the account's
// identity and granted scopes, never a token. Its keys are published output,
// so the tags keep them whatever the fields are called.
type accountView struct {
	Name     string   `json:"Name"`
	Login    string   `json:"Login"`
	UserID   string   `json:"UserID"`
	ClientID string   `json:"ClientID"`
	Scopes   []string `json:"Scopes"`
}
