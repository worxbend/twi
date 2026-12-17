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

	exists, err := s.checkCredentialFile(loadErr)
	if err != nil {
		return auth.SavedCredential{}, false, err
	}
	if !exists {
		return auth.SavedCredential{}, false, nil
	}

	file, err := openCredentialFileNoFollow(s.plan.Path)
	if errors.Is(err, os.ErrNotExist) {
		return auth.SavedCredential{}, false, nil
	}
	if err != nil {
		return auth.SavedCredential{}, false, loadErr(err)
	}
	defer file.Close()

	data, err := credentialPolicy().ReadOpenFile(s.plan.Path, file, maxCredentialFileBytes)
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
	dir := filepath.Dir(s.plan.Path)
	if err := policy.EnsureDir(dir); err != nil {
		return credentialOperationError("prepare credential directory", dir, err, record.Redactor())
	}
	if err := policy.CheckReplaceTarget(s.plan.Path); err != nil {
		return credentialOperationError("prepare credential file", s.plan.Path, err, record.Redactor())
	}
	if err := policy.WriteAtomic(ctx, s.plan.Path, data, CredentialFileMode); err != nil {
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
	exists, err := s.checkCredentialFile(deleteErr)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if err := os.Remove(s.plan.Path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return deleteErr(err)
	}
	if err := privatefs.SyncDir(filepath.Dir(s.plan.Path)); err != nil {
		return credentialOperationError("sync credential directory", filepath.Dir(s.plan.Path), err, secret.Redactor{})
	}
	return nil
}

// checkCredentialFile stats the credential file and validates its directory
// and file type, wrapping failures with wrapErr; load checks the file owner
// and mode after open. It reports false without an error when the file does not exist.
func (s *CredentialFileStore) checkCredentialFile(wrapErr func(error) error) (bool, error) {
	info, err := os.Lstat(s.plan.Path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, wrapErr(err)
	}
	policy := credentialPolicy()
	if err := policy.CheckDir(filepath.Dir(s.plan.Path)); err != nil {
		return false, wrapErr(err)
	}
	if err := policy.CheckFileType(info); err != nil {
		return false, wrapErr(err)
	}
	return true, nil
}
