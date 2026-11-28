package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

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

// CredentialFileStore persists Twitch OAuth credentials to the restrictive
// local JSON fallback file.
type CredentialFileStore struct {
	plan CredentialFilePlan
}

var _ CredentialStore = (*CredentialFileStore)(nil)

// NewDefaultCredentialFileStore creates the default platform config-directory
// fallback store.
func NewDefaultCredentialFileStore() (*CredentialFileStore, error) {
	plan, err := NewCredentialFilePlan("")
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
		return nil, plan.validateError(err, auth.Redactor{})
	}
	if err := platform.validate(); err != nil {
		return nil, credentialOperationError("prepare credential storage", plan.Path, err, auth.Redactor{})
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

// StoreLabel returns the user-facing name for diagnostics.
func (s *CredentialFileStore) StoreLabel() string {
	return "credential file"
}

// StoreLocation returns the user-facing storage location for diagnostics.
func (s *CredentialFileStore) StoreLocation() string {
	return s.Path()
}

// LoadCredentials reads and parses the fallback credential file. A missing
// directory or file is reported as an empty store.
func (s *CredentialFileStore) LoadCredentials(ctx context.Context) (CredentialRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return CredentialRecord{}, false, err
	}
	if s == nil {
		return CredentialRecord{}, false, nil
	}
	if err := s.plan.Validate(); err != nil {
		return CredentialRecord{}, false, s.plan.validateError(err, auth.Redactor{})
	}
	loadErr := func(err error) error {
		return credentialOperationError("load credential file", s.plan.Path, err, auth.Redactor{})
	}

	exists, err := s.checkCredentialFile(loadErr)
	if err != nil {
		return CredentialRecord{}, false, err
	}
	if !exists {
		return CredentialRecord{}, false, nil
	}

	file, err := openCredentialFileNoFollow(s.plan.Path)
	if err != nil {
		return CredentialRecord{}, false, loadErr(err)
	}
	defer file.Close()

	openedInfo, err := file.Stat()
	if err != nil {
		return CredentialRecord{}, false, loadErr(err)
	}
	if err := validateCredentialFileInfo(s.plan.Path, openedInfo); err != nil {
		return CredentialRecord{}, false, loadErr(err)
	}

	data, err := io.ReadAll(io.LimitReader(file, maxCredentialFileBytes+1))
	if err != nil {
		return CredentialRecord{}, false, loadErr(err)
	}
	if len(data) > maxCredentialFileBytes {
		return CredentialRecord{}, false, credentialMalformedPayloadError("load credential file", s.plan.Path, errors.New("credential file is too large"))
	}

	record, err := ParseCredentialFile(data)
	if err != nil {
		return CredentialRecord{}, false, credentialMalformedPayloadError("load credential file", s.plan.Path, err)
	}
	return record, true, nil
}

// SaveCredentials atomically replaces the fallback credential file with record.
func (s *CredentialFileStore) SaveCredentials(ctx context.Context, record CredentialRecord) error {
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

	dir := filepath.Dir(s.plan.Path)
	if err := ensureCredentialDirectory(dir); err != nil {
		return credentialOperationError("prepare credential directory", dir, err, record.Redactor())
	}
	if err := validateCredentialReplacementTarget(s.plan.Path); err != nil {
		return credentialOperationError("prepare credential file", s.plan.Path, err, record.Redactor())
	}
	if err := writeCredentialFileAtomically(ctx, s.plan.Path, data, s.plan.FileMode); err != nil {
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
		return s.plan.validateError(err, auth.Redactor{})
	}
	deleteErr := func(err error) error {
		return credentialOperationError("delete credential file", s.plan.Path, err, auth.Redactor{})
	}
	exists, err := s.checkCredentialFile(deleteErr)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if err := os.Remove(s.plan.Path); err != nil {
		return deleteErr(err)
	}
	if err := syncCredentialDirectory(filepath.Dir(s.plan.Path)); err != nil {
		return credentialOperationError("sync credential directory", filepath.Dir(s.plan.Path), err, auth.Redactor{})
	}
	return nil
}

// checkCredentialFile stats the credential file and validates its directory
// and file type, wrapping failures with wrapErr; load checks the file mode after
// open. It reports false without an error when the file does not exist.
func (s *CredentialFileStore) checkCredentialFile(wrapErr func(error) error) (bool, error) {
	info, err := os.Lstat(s.plan.Path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, wrapErr(err)
	}
	if err := validateCredentialDirectory(filepath.Dir(s.plan.Path)); err != nil {
		return false, wrapErr(err)
	}
	if err := validateCredentialFileType(info); err != nil {
		return false, wrapErr(err)
	}
	return true, nil
}

func validateCredentialDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	return validateCredentialDirectoryInfo(dir, info)
}

func ensureCredentialDirectory(dir string) error {
	created := false
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, CredentialDirectoryMode); err != nil {
			return err
		}
		created = true
	} else if err != nil {
		return err
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if created {
		if err := os.Chmod(dir, CredentialDirectoryMode); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
		if err != nil {
			return err
		}
	}
	return validateCredentialDirectoryInfo(dir, info)
}

func validateCredentialDirectoryInfo(dir string, info fs.FileInfo) error {
	mode := info.Mode()
	if mode&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: credential directory is a symlink", ErrInsecureCredentialPermissions)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: credential directory is not a directory", ErrInsecureCredentialPermissions)
	}
	return withChmodHint(ValidateCredentialDirectoryMode(mode), dir, CredentialDirectoryMode)
}

func validateCredentialReplacementTarget(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return validateCredentialFileType(info) // the rename installs a 0600 file
}

func validateCredentialFileInfo(path string, info fs.FileInfo) error {
	if err := validateCredentialFileType(info); err != nil {
		return err
	}
	return withChmodHint(ValidateCredentialFileMode(info.Mode()), path, CredentialFileMode)
}

func writeCredentialFileAtomically(ctx context.Context, path string, data []byte, mode fs.FileMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-")
	if err != nil {
		return err
	}
	tmpPath := file.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tmpPath)
		}
	}()

	closeFile := func() error {
		if file == nil {
			return nil
		}
		err := file.Close()
		file = nil
		return err
	}

	if err := file.Chmod(mode); err != nil {
		_ = closeFile()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = closeFile()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = closeFile()
		return err
	}
	if err := closeFile(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateCredentialTempFile(tmpPath, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	removeTemp = false
	if err := syncCredentialDirectory(dir); err != nil {
		return err
	}
	return nil
}

func validateCredentialTempFile(path string, mode fs.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if err := validateCredentialFileInfo(path, info); err != nil {
		return err
	}
	if info.Mode().Perm() != mode {
		return fmt.Errorf("%w: credential temp file mode %s", ErrInsecureCredentialPermissions, info.Mode().Perm())
	}
	return nil
}

func syncCredentialDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Sync(); err != nil && !errors.Is(err, os.ErrInvalid) {
		return err
	}
	return nil
}

type credentialFilePlatform struct {
	Supported bool
	Reason    string
	Action    string
}

func (p credentialFilePlatform) validate() error {
	if p.Supported {
		return nil
	}
	reason := strings.TrimSpace(p.Reason)
	if reason == "" {
		reason = "credential-file fallback is disabled on this platform"
	}
	action := strings.TrimSpace(p.Action)
	if action != "" {
		reason += "; " + action
	}
	return fmt.Errorf("%w: %s", ErrUnsupportedCredentialFilePlatform, reason)
}
