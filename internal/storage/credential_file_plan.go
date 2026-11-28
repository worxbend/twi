package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
)

const (
	// CredentialFileRecordVersion is the JSON record version used by the
	// restrictive file fallback credential store.
	CredentialFileRecordVersion = 1
	// CredentialDirectoryMode is the mode used for directories that contain
	// persisted credential material.
	CredentialDirectoryMode fs.FileMode = 0o700
	// CredentialFileMode is the only mode used when creating fallback
	// credential files.
	CredentialFileMode fs.FileMode = 0o600
)

// CredentialFilePlan describes the restrictive local JSON file fallback. This
// plan is intentionally separate from the current flat config file.
type CredentialFilePlan struct {
	Path          string
	DirectoryMode fs.FileMode
	FileMode      fs.FileMode
	FormatVersion int
	Migration     CredentialMigration
}

// CredentialMigration documents how existing flat config/env credentials move
// into storage. T009 defines explicit migration only; T010 owns any file I/O.
type CredentialMigration string

const (
	// CredentialMigrationExplicitOnly means login/setup may save credentials
	// after user action, but config/env secrets are not copied automatically.
	CredentialMigrationExplicitOnly CredentialMigration = "explicit-only"
)

// DefaultCredentialFilePath returns the platform config-directory path for the
// fallback credential file.
func DefaultCredentialFilePath() (string, error) { return paths.System().CredentialFile() }

// NewCredentialFilePlan returns the default fallback file plan for path. When
// path is empty, the platform config-directory credential path is used.
func NewCredentialFilePlan(path string) (CredentialFilePlan, error) {
	if path == "" {
		defaultPath, err := DefaultCredentialFilePath()
		if err != nil {
			return CredentialFilePlan{}, err
		}
		path = defaultPath
	}
	plan := CredentialFilePlan{
		Path:          path,
		DirectoryMode: CredentialDirectoryMode,
		FileMode:      CredentialFileMode,
		FormatVersion: CredentialFileRecordVersion,
		Migration:     CredentialMigrationExplicitOnly,
	}
	return plan, plan.Validate()
}

// Validate reports whether the plan uses a path, version, and restrictive
// modes suitable for storing credential material.
func (p CredentialFilePlan) Validate() error {
	if filepath.Clean(p.Path) == "." || p.Path == "" {
		return errors.New("credential file path is required")
	}
	if err := ValidateCredentialDirectoryMode(p.DirectoryMode); err != nil {
		return fmt.Errorf("credential directory mode: %w", err)
	}
	if err := ValidateCredentialFileMode(p.FileMode); err != nil {
		return fmt.Errorf("credential file mode: %w", err)
	}
	if p.FormatVersion != CredentialFileRecordVersion {
		return fmt.Errorf("%w: %d", ErrUnsupportedCredentialFileFormat, p.FormatVersion)
	}
	if p.Migration != CredentialMigrationExplicitOnly {
		return fmt.Errorf("unsupported credential migration policy: %s", p.Migration)
	}
	return nil
}

// validateError wraps a plan validation failure in the standard
// credential-file operation error shape.
func (p CredentialFilePlan) validateError(err error, redactor auth.Redactor) error {
	return credentialOperationError("validate credential file plan", p.Path, err, redactor)
}

// ValidateCredentialDirectoryMode rejects permission bits beyond
// CredentialDirectoryMode and special bits; stricter modes expose nothing.
func ValidateCredentialDirectoryMode(mode fs.FileMode) error {
	if mode.Perm()&^CredentialDirectoryMode != 0 {
		return fmt.Errorf("%w: directory mode %s", ErrInsecureCredentialPermissions, mode.Perm())
	}
	if special := credentialSpecialModeBits(mode); special != 0 {
		return fmt.Errorf("%w: directory special mode bits %s", ErrInsecureCredentialPermissions, special)
	}
	return nil
}

// ValidateCredentialFileMode rejects permission bits beyond
// CredentialFileMode and special bits; stricter modes expose nothing.
func ValidateCredentialFileMode(mode fs.FileMode) error {
	if mode.Perm()&^CredentialFileMode != 0 {
		return fmt.Errorf("%w: file mode %s", ErrInsecureCredentialPermissions, mode.Perm())
	}
	if special := credentialSpecialModeBits(mode); special != 0 {
		return fmt.Errorf("%w: file special mode bits %s", ErrInsecureCredentialPermissions, special)
	}
	return nil
}

func credentialSpecialModeBits(mode fs.FileMode) fs.FileMode {
	return mode & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
}
