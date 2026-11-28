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
// plan is intentionally separate from the current flat config file. The modes
// and record version are fixed: CredentialDirectoryMode, CredentialFileMode
// and CredentialFileRecordVersion.
type CredentialFilePlan struct {
	Path string
}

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
	plan := CredentialFilePlan{Path: path}
	return plan, plan.Validate()
}

// Validate reports whether the plan names a credential file path.
func (p CredentialFilePlan) Validate() error {
	if filepath.Clean(p.Path) == "." || p.Path == "" {
		return errors.New("credential file path is required")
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
