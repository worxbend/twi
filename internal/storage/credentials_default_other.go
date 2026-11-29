//go:build !unix

package storage

import (
	"fmt"

	"github.com/worxbend/twi/internal/paths"
)

// NewDefaultCredentialStore reports that this platform has no supported
// saved-credential backend.
func NewDefaultCredentialStore(paths.Env) (CredentialStore, error) {
	return nil, fmt.Errorf(
		"%w: saved credential persistence is disabled on this platform; use environment variables or a private flat config file for Twitch credentials",
		ErrUnsupportedCredentialFilePlatform,
	)
}
