package bootstrap

import (
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/storage"
)

// The credential file store is the credentials.Store adapter, and it names
// its location, which keys its credential lock.
var (
	_ credentials.Store     = (*storage.CredentialFileStore)(nil)
	_ credentials.Describer = (*storage.CredentialFileStore)(nil)
)

// openCredentialStore opens the credential store of account under env: the
// named account's file, or the default store when account is empty.
func openCredentialStore(env paths.Env, account string) (credentials.Store, error) {
	if account != "" {
		store, err := storage.NewNamedCredentialStore(env, account)
		if err != nil {
			return nil, err
		}
		return store, nil
	}
	store, err := storage.NewDefaultCredentialStore(env)
	if err != nil {
		return nil, err
	}
	return store, nil
}
