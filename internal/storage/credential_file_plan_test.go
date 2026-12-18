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
	if got := credentialPolicy().MaxDirMode; got != fs.FileMode(0o700) {
		t.Fatalf("directory mode = %s, want 0700", got)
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
	policy := credentialPolicy()
	for _, mode := range []fs.FileMode{0o600, 0o400, 0o200, 0o000} {
		if err := policy.CheckFileMode(mode); err != nil {
			t.Fatalf("CheckFileMode(%#o) returned error: %v", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o700, 0o640, 0o604, 0o666, 0o777, fs.ModeSetuid | 0o600, fs.ModeSetgid | 0o600, fs.ModeSticky | 0o600} {
		if err := policy.CheckFileMode(mode); !errors.Is(err, ErrInsecureCredentialPermissions) {
			t.Fatalf("CheckFileMode(%#o) = %v, want ErrInsecureCredentialPermissions", mode, err)
		}
	}

	for _, mode := range []fs.FileMode{0o700, 0o500, 0o300, 0o000} {
		if err := policy.CheckDirMode(mode); err != nil {
			t.Fatalf("CheckDirMode(%#o) returned error: %v", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o750, 0o705, 0o777, fs.ModeSetuid | 0o700, fs.ModeSetgid | 0o700, fs.ModeSticky | 0o700} {
		if err := policy.CheckDirMode(mode); !errors.Is(err, ErrInsecureCredentialPermissions) {
			t.Fatalf("CheckDirMode(%#o) = %v, want ErrInsecureCredentialPermissions", mode, err)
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
