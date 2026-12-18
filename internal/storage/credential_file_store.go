package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/privatefs"
	"github.com/worxbend/twi/internal/secret"
)

// CredentialFileStore persists Twitch OAuth credentials to the restrictive
// local JSON fallback file.
type CredentialFileStore struct {
	plan CredentialFilePlan
}

var _ CredentialStore = (*CredentialFileStore)(nil)

// NewDefaultCredentialFileStore creates the fallback store at env's platform
// config-directory credential path.
func NewDefaultCredentialFileStore(env paths.Env) (*CredentialFileStore, error) {
	path, err := env.CredentialFile()
	if err != nil {
		return nil, err
	}
	plan, err := NewCredentialFilePlan(path)
	if err != nil {
		return nil, err
	}
	return NewCredentialFileStore(plan)
}

// NewCredentialFileStore creates a fallback file store for plan.
func NewCredentialFileStore(plan CredentialFilePlan) (*CredentialFileStore, error) {
	return newCredentialFileStoreForPlatform(plan, credentialFilePlatformPolicy())
}

func newCredentialFileStoreForPlatform(plan CredentialFilePlan, platform credentialFilePlatform) (*CredentialFileStore, error) {
	if err := plan.Validate(); err != nil {
		return nil, plan.validateError(err, secret.Redactor{})
	}
	if err := platform.validate(); err != nil {
		return nil, credentialOperationError("prepare credential storage", plan.Path, err, secret.Redactor{})
	}
	return &CredentialFileStore{plan: plan}, nil
}

// Plan returns the immutable fallback store plan.
func (s *CredentialFileStore) Plan() CredentialFilePlan {
	if s == nil {
		return CredentialFilePlan{}
	}
	return s.plan
}

// Path returns the fallback credential file path.
func (s *CredentialFileStore) Path() string {
	if s == nil {
		return ""
	}
	return s.plan.Path
}

// Label returns the user-facing name for diagnostics.
func (s *CredentialFileStore) Label() string {
	return "credential file"
}

// Location returns the user-facing storage location for diagnostics.
func (s *CredentialFileStore) Location() string {
	return s.Path()
}

// LoadCredentials reads and parses the fallback credential file. A missing
// directory or file is reported as an empty store.
func (s *CredentialFileStore) LoadCredentials(ctx context.Context) (auth.SavedCredential, bool, error) {
	if err := ctx.Err(); err != nil {
		return auth.SavedCredential{}, false, err
	}
	if s == nil {
		return auth.SavedCredential{}, false, nil
	}
	if err := s.plan.Validate(); err != nil {
		return auth.SavedCredential{}, false, s.plan.validateError(err, secret.Redactor{})
	}
	loadErr := func(err error) error {
		return credentialOperationError("load credential file", s.plan.Path, err, secret.Redactor{})
	}

	dir, exists, err := s.openCredentialDir(loadErr)
	if err != nil || !exists {
		return auth.SavedCredential{}, false, err
	}
	defer dir.Close()

	data, err := dir.ReadFile(filepath.Base(s.plan.Path), maxCredentialFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return auth.SavedCredential{}, false, nil
	}
	if errors.Is(err, privatefs.ErrTooLarge) {
		return auth.SavedCredential{}, false, credentialMalformedPayloadError("load credential file", s.plan.Path, errors.New("credential file is too large"))
	}
	if err != nil {
		return auth.SavedCredential{}, false, loadErr(err)
	}

	record, err := ParseCredentialFile(data)
	if err != nil {
		return auth.SavedCredential{}, false, credentialMalformedPayloadError("load credential file", s.plan.Path, err)
	}
	return record, true, nil
}

// SaveCredentials atomically replaces the fallback credential file with record.
func (s *CredentialFileStore) SaveCredentials(ctx context.Context, record auth.SavedCredential) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return errors.New("save credential file: credential store is not configured")
	}
	if err := s.plan.Validate(); err != nil {
		return s.plan.validateError(err, record.Redactor())
	}

	data, err := MarshalCredentialFile(record)
	if err != nil {
		return credentialOperationError("marshal credential file", s.plan.Path, err, record.Redactor())
	}

	policy := credentialPolicy()
	dirPath := filepath.Dir(s.plan.Path)
	if err := policy.EnsureDir(dirPath); err != nil {
		return credentialOperationError("prepare credential directory", dirPath, err, record.Redactor())
	}
	if err := policy.CheckReplaceTarget(s.plan.Path); err != nil {
		return credentialOperationError("prepare credential file", s.plan.Path, err, record.Redactor())
	}
	dir, err := privatefs.OpenDir(policy, dirPath)
	if err != nil {
		return credentialOperationError("prepare credential directory", dirPath, err, record.Redactor())
	}
	defer dir.Close()
	if err := dir.WriteAtomic(ctx, filepath.Base(s.plan.Path), data, CredentialFileMode); err != nil {
		return credentialOperationError("save credential file", s.plan.Path, err, record.Redactor())
	}
	return nil
}

// DeleteCredentials removes the fallback credential file without following a
// symlink at the credential-file path.
func (s *CredentialFileStore) DeleteCredentials(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return nil
	}
	if err := s.plan.Validate(); err != nil {
		return s.plan.validateError(err, secret.Redactor{})
	}
	deleteErr := func(err error) error {
		return credentialOperationError("delete credential file", s.plan.Path, err, secret.Redactor{})
	}
	dir, exists, err := s.openCredentialDir(deleteErr)
	if err != nil || !exists {
		return err
	}
	defer dir.Close()
	if err := dir.Remove(filepath.Base(s.plan.Path)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return deleteErr(err)
	}
	if err := dir.Sync(); err != nil {
		return credentialOperationError("sync credential directory", filepath.Dir(s.plan.Path), err, secret.Redactor{})
	}
	return nil
}

// openCredentialDir opens the credential file's directory after the
// credential policy's directory checks, so the file is read, replaced or
// removed in the directory judged (privatefs.Dir, which also judges the
// file's type), wrapping failures with wrapErr. It reports false without an
// error, and without judging the directory, when the file does not exist.
func (s *CredentialFileStore) openCredentialDir(wrapErr func(error) error) (*privatefs.Dir, bool, error) {
	_, err := os.Lstat(s.plan.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, wrapErr(err)
	}
	dir, err := privatefs.OpenDir(credentialPolicy(), filepath.Dir(s.plan.Path))
	if err != nil {
		return nil, false, wrapErr(err)
	}
	return dir, true, nil
}
