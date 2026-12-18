package storage

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/worxbend/twi/internal/privatefs"
	"github.com/worxbend/twi/internal/secret"
)

const (
	// CredentialFileRecordVersion is the JSON record version used by the
	// restrictive file fallback credential store.
	CredentialFileRecordVersion = 1
	// CredentialFileMode is the only mode used when creating fallback
	// credential files.
	CredentialFileMode fs.FileMode = 0o600
)

// CredentialFilePlan describes the restrictive local JSON file fallback. This
// plan is intentionally separate from the current flat config file. The file
// mode and record version are fixed: CredentialFileMode and
// CredentialFileRecordVersion. The directory rule is the MaxDirMode of
// privatefs.CredentialPolicy.
type CredentialFilePlan struct {
	Path string
}

// NewCredentialFilePlan returns the fallback file plan for path. The platform
// config-directory path comes from paths.Env.CredentialFile.
func NewCredentialFilePlan(path string) (CredentialFilePlan, error) {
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
func (p CredentialFilePlan) validateError(err error, redactor secret.Redactor) error {
	return credentialOperationError("validate credential file plan", p.Path, err, redactor)
}

// credentialPolicy is the privatefs credential policy reporting violations
// as ErrInsecureCredentialPermissions.
func credentialPolicy() privatefs.Policy {
	policy := privatefs.CredentialPolicy()
	policy.Err = ErrInsecureCredentialPermissions
	return policy
}
