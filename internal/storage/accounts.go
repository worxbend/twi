package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/privatefs"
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
	dirFile, exists, err := openAccountsDir(dir)
	if err != nil {
		return nil, nil, err
	}
	if !exists {
		return []string{}, nil, nil
	}
	defer dirFile.Close()
	entries, err := dirFile.ReadDir(-1)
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
	slices.Sort(names)
	return names, skipped, nil
}

// openAccountsDir opens dir without following a symlink and validates the
// opened directory descriptor against credentialPolicy. On an open failure,
// it falls back to CheckDir so symlink and permission violations preserve
// ErrInsecureCredentialPermissions diagnostics.
func openAccountsDir(dir string) (*os.File, bool, error) {
	file, err := privatefs.OpenReadNoFollow(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		if checkErr := credentialPolicy().CheckDir(dir); checkErr != nil {
			if errors.Is(checkErr, os.ErrNotExist) {
				return nil, false, nil
			}
			return nil, false, checkErr
		}
		return nil, false, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, false, err
	}
	if err := credentialPolicy().CheckDirInfo(dir, info); err != nil {
		_ = file.Close()
		return nil, false, err
	}
	return file, true, nil
}

// checkAccountEntry reports why entry, the record of account name in dir,
// cannot be listed: its name, its type, owner and mode
// (privatefs.CheckFileInfo, with the chown or chmod that fixes them), then
// whether it opens for reading and still satisfies credentialPolicy on the
// opened descriptor.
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
	openedInfo, statErr := file.Stat()
	closeErr := file.Close()
	if statErr != nil {
		return statErr
	}
	if err := credentialPolicy().CheckFileInfo(path, openedInfo); err != nil {
		return err
	}
	return closeErr
}
