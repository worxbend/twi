package bootstrap

import (
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/storage"
)

// The credential file store is the credentials.Store adapter, and it names
// its location, which keys its credential lock.
var (
	_ credentials.Store     = (*storage.CredentialFileStore)(nil)
	_ credentials.Describer = (*storage.CredentialFileStore)(nil)
)
