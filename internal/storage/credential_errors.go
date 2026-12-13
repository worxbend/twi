package storage

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/worxbend/twi/internal/secret"
)

var (
	// ErrInsecureCredentialPermissions reports a file or directory mode, type
	// or owner that is unsuitable for credential storage.
	ErrInsecureCredentialPermissions = errors.New("insecure credential permissions")
	// ErrUnsupportedCredentialFilePlatform reports that the restrictive local
	// credential-file fallback is unavailable for the current platform.
	ErrUnsupportedCredentialFilePlatform = errors.New("unsupported credential file platform")
	// ErrUnsupportedCredentialFileFormat reports a credential record with an
	// unsupported schema version.
	ErrUnsupportedCredentialFileFormat = errors.New("unsupported credential file format")
	// ErrMalformedCredentialFile reports a credential file that could not be
	// decoded as the storage-owned fallback JSON format.
	ErrMalformedCredentialFile = errors.New("malformed credential file")
)

type credentialStoreError struct {
	message string
	matches []error
}

func (e credentialStoreError) Error() string {
	return e.message
}

func (e credentialStoreError) Is(target error) bool {
	for _, match := range e.matches {
		if errors.Is(match, target) {
			return true
		}
	}
	return false
}

func credentialOperationError(action, location string, err error, redactor secret.Redactor) error {
	if err == nil {
		return nil
	}
	return credentialStoreError{
		message: sanitizedCredentialMessage(action, location, err.Error(), redactor),
		matches: credentialErrorMatches(err),
	}
}

func credentialMalformedPayloadError(action, location string, err error) error {
	matches := []error{ErrMalformedCredentialFile}
	if errors.Is(err, ErrUnsupportedCredentialFileFormat) {
		matches = append(matches, ErrUnsupportedCredentialFileFormat)
	}
	return credentialStoreError{
		message: sanitizedCredentialMessage(action, location, ErrMalformedCredentialFile.Error(), secret.Redactor{}),
		matches: matches,
	}
}

func sanitizedCredentialMessage(action, path, detail string, redactor secret.Redactor) string {
	var builder strings.Builder
	builder.WriteString(action)
	if strings.TrimSpace(path) != "" {
		builder.WriteString(" ")
		builder.WriteString(path)
	}
	if strings.TrimSpace(detail) != "" {
		builder.WriteString(": ")
		builder.WriteString(detail)
	}
	message := builder.String()
	message = redactor.Redact(message)
	return secret.NewRedactor().Redact(message)
}

func credentialErrorMatches(err error) []error {
	var matches []error
	for _, candidate := range []error{
		ErrInsecureCredentialPermissions,
		ErrUnsupportedCredentialFilePlatform,
		ErrUnsupportedCredentialFileFormat,
		ErrMalformedCredentialFile,
		fs.ErrPermission,
		fs.ErrExist,
		fs.ErrNotExist,
		context.Canceled,
		context.DeadlineExceeded,
	} {
		if errors.Is(err, candidate) {
			matches = append(matches, candidate)
		}
	}
	return matches
}
