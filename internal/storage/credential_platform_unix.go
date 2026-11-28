//go:build unix

package storage

import (
	"os"

	"github.com/worxbend/twi/internal/privatefs"
)

func credentialFilePlatformPolicy() credentialFilePlatform {
	return credentialFilePlatform{Supported: true}
}

func openCredentialFileNoFollow(path string) (*os.File, error) {
	return privatefs.OpenNoFollow(path, os.O_RDONLY, 0)
}
