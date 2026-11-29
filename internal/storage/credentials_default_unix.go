//go:build unix

package storage

import "github.com/worxbend/twi/internal/paths"

// NewDefaultCredentialStore returns the supported saved-credential backend for
// Unix builds, under env's config directory.
func NewDefaultCredentialStore(env paths.Env) (CredentialStore, error) {
	return NewDefaultCredentialFileStore(env)
}
