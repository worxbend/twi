package storage

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
)

// ValidateAccountName forwards to auth.ValidateAccountName while callers
// migrate (T-205).
func ValidateAccountName(name string) error { return auth.ValidateAccountName(name) }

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

// ListNamedAccounts lists only regular account records under env's validated
// private accounts directory. It never reads or emits token material and
// rejects symlink entries.
func ListNamedAccounts(env paths.Env) ([]string, error) {
	dir, err := env.AccountsDir()
	if err != nil {
		return nil, err
	}
	if err = credentialPolicy().CheckDir(dir); errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	} else if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".json")
		if auth.ValidateAccountName(name) != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || entry.Type()&os.ModeSymlink != 0 {
			return nil, ErrInsecureCredentialPermissions
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}
