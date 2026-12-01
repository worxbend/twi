package storage

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestCredentialFilePlanUsesRestrictiveDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credentials.json")
	plan, err := NewCredentialFilePlan(path)
	if err != nil {
		t.Fatalf("NewCredentialFilePlan returned error: %v", err)
	}
	if plan.Path != path {
		t.Fatalf("plan path = %q, want %q", plan.Path, path)
	}
	if CredentialDirectoryMode != fs.FileMode(0o700) {
		t.Fatalf("directory mode = %s, want 0700", CredentialDirectoryMode)
	}
	if CredentialFileMode != fs.FileMode(0o600) {
		t.Fatalf("file mode = %s, want 0600", CredentialFileMode)
	}
	if CredentialFileRecordVersion != 1 {
		t.Fatalf("format version = %d, want 1", CredentialFileRecordVersion)
	}
}

func TestCredentialPermissionValidationRejectsGroupWorldAndExecutableModes(t *testing.T) {
	// SEC-006: modes stricter than 0600/0700 expose nothing and are accepted.
	for _, mode := range []fs.FileMode{0o600, 0o400, 0o200, 0o000} {
		if err := ValidateCredentialFileMode(mode); err != nil {
			t.Fatalf("ValidateCredentialFileMode(%#o) returned error: %v", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o700, 0o640, 0o604, 0o666, 0o777, fs.ModeSetuid | 0o600, fs.ModeSetgid | 0o600, fs.ModeSticky | 0o600} {
		if err := ValidateCredentialFileMode(fs.FileMode(mode)); !errors.Is(err, ErrInsecureCredentialPermissions) {
			t.Fatalf("ValidateCredentialFileMode(%#o) = %v, want ErrInsecureCredentialPermissions", mode, err)
		}
	}

	for _, mode := range []fs.FileMode{0o700, 0o500, 0o300, 0o000} {
		if err := ValidateCredentialDirectoryMode(mode); err != nil {
			t.Fatalf("ValidateCredentialDirectoryMode(%#o) returned error: %v", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o750, 0o705, 0o777, fs.ModeSetuid | 0o700, fs.ModeSetgid | 0o700, fs.ModeSticky | 0o700} {
		if err := ValidateCredentialDirectoryMode(fs.FileMode(mode)); !errors.Is(err, ErrInsecureCredentialPermissions) {
			t.Fatalf("ValidateCredentialDirectoryMode(%#o) = %v, want ErrInsecureCredentialPermissions", mode, err)
		}
	}
}

func TestCredentialFilePlanValidationRequiresPath(t *testing.T) {
	for _, path := range []string{"", "."} {
		if err := (CredentialFilePlan{Path: path}).Validate(); err == nil {
			t.Fatalf("Validate accepted path %q", path)
		}
		if _, err := NewCredentialFileStore(CredentialFilePlan{Path: path}); err == nil {
			t.Fatalf("NewCredentialFileStore accepted path %q", path)
		}
	}
	if err := (CredentialFilePlan{Path: filepath.Join(t.TempDir(), "credentials.json")}).Validate(); err != nil {
		t.Fatalf("Validate rejected a credential file path: %v", err)
	}
}
