//go:build unix

package storage

func credentialFilePlatformPolicy() credentialFilePlatform {
	return credentialFilePlatform{Supported: true}
}
