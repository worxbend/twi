package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
)

// NewNamedCredentialStore uses the existing private-file persistence contract,
// under env's accounts directory. Explicit selection never falls back to the
// default store or environment token.
func NewNamedCredentialStore(env paths.Env, name string) (*CredentialFileStore, error) {
	if err := auth.ValidateAccountName(name); err != nil {
		return nil, err
	}
	dir, err := env.AccountsDir()
	if err != nil {
		return nil, err
	}
	plan, err := NewCredentialFilePlan(filepath.Join(dir, name+".json"))
	if err != nil {
		return nil, err
	}
	return NewCredentialFileStore(plan)
}

// ListNamedAccounts lists the account records under env's validated private
// accounts directory. It never reads or emits token material. Only *.json
// entries are account records; other entries are ignored. A record twi
// cannot use (an invalid name, a symlink or non-regular file, another
// owner, a mode beyond CredentialFileMode, or a file it cannot open) is left
// out of names and reported in skipped, naming the entry, so one stray entry
// never hides the valid accounts (SEC-025). err reports a directory that
// cannot be checked or read.
func ListNamedAccounts(env paths.Env) (names []string, skipped []error, err error) {
	dir, err := env.AccountsDir()
	if err != nil {
		return nil, nil, err
	}
	if err = credentialPolicy().CheckDir(dir); errors.Is(err, os.ErrNotExist) {
		return []string{}, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	names = []string{}
	for _, entry := range entries {
		name, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord {
			continue
		}
		if err := checkAccountEntry(dir, name, entry); err != nil {
			skipped = append(skipped, fmt.Errorf("account entry %q: %w", entry.Name(), err))
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, skipped, nil
}

// checkAccountEntry reports why entry, the record of account name in dir,
// cannot be listed: its name, its type, owner and mode
// (privatefs.CheckFileInfo, with the chown or chmod that fixes them), then
// whether it opens for reading.
func checkAccountEntry(dir, name string, entry fs.DirEntry) error {
	if err := auth.ValidateAccountName(name); err != nil {
		return err
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, entry.Name())
	if err := credentialPolicy().CheckFileInfo(path, info); err != nil {
		return err
	}
	file, err := openCredentialFileNoFollow(path)
	if err != nil {
		return err
	}
	return file.Close()
}
