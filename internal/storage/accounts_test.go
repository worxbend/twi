package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
)

func TestNamedAccountPrivateStore(t *testing.T) {
	skipIfNotUnix(t, "Unix permission bits")
	t.Parallel()
	env := paths.FromEnviron([]string{"XDG_CONFIG_HOME=" + t.TempDir(), "HOME=" + t.TempDir()})
	store, err := NewNamedCredentialStore(env, "work")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "viewer", AccessToken: secret.NewSecret("fake-account-token")}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode=%v", info.Mode())
	}
	parent, err := os.Stat(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatal(err)
	}
	if parent.Mode().Perm() != 0700 {
		t.Fatalf("directory mode=%v", parent.Mode())
	}
	names, skipped, err := ListNamedAccounts(env)
	if err != nil || len(skipped) != 0 {
		t.Fatalf("err=%v skipped=%v", err, skipped)
	}
	if !slices.Equal(names, []string{"work"}) {
		t.Fatalf("names=%v", names)
	}
	if err := os.Symlink(store.Path(), filepath.Join(filepath.Dir(store.Path()), "symlink.json")); err != nil {
		t.Fatal(err)
	}
	// SEC-025 (T-173): a symlink entry is skipped and reported; it no longer
	// fails the whole listing.
	names, skipped, err = ListNamedAccounts(env)
	if err != nil {
		t.Fatalf("symlink entry failed the listing: %v", err)
	}
	if !slices.Equal(names, []string{"work"}) || len(skipped) != 1 || !errors.Is(skipped[0], ErrInsecureCredentialPermissions) {
		t.Fatalf("symlink account accepted or unreported: names=%v skipped=%v", names, skipped)
	}
}

// SEC-025 (T-173): one stray entry never hides the valid accounts. Each bad
// *.json entry is left out and reported by name, with no token material;
// entries without the .json suffix are not account records and stay silent.
func TestListNamedAccountsSkipsAndReportsBadEntries(t *testing.T) {
	t.Parallel()
	skipIfNotUnix(t, "symlink and mode checks are Unix-specific")
	env := paths.FromEnviron([]string{"XDG_CONFIG_HOME=" + t.TempDir(), "HOME=" + t.TempDir()})
	store, err := NewNamedCredentialStore(env, "work")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCredentials(context.Background(), auth.SavedCredential{Login: "viewer", AccessToken: secret.NewSecret("fake-account-token")}); err != nil {
		t.Fatal(err)
	}
	want := writeBadAccountEntries(t, store.Path())

	names, skipped, err := ListNamedAccounts(env)

	if err != nil {
		t.Fatalf("a stray entry failed the listing: %v", err)
	}
	if !slices.Equal(names, []string{"work"}) {
		t.Fatalf("names=%v", names)
	}
	if len(skipped) != len(want) {
		t.Fatalf("skipped=%v, want one report per bad entry %v", skipped, want)
	}
	for entry, sentinel := range want {
		i := slices.IndexFunc(skipped, func(report error) bool {
			return strings.HasPrefix(report.Error(), "account entry "+entry+": ")
		})
		if i < 0 {
			t.Fatalf("no skip report for %s in %v", entry, skipped)
		}
		if sentinel != nil && !errors.Is(skipped[i], sentinel) {
			t.Fatalf("skip report %q does not match %v", skipped[i], sentinel)
		}
	}
	for _, report := range skipped {
		if strings.Contains(report.Error(), "fake-") {
			t.Fatalf("skip report leaks token material: %v", report)
		}
		if strings.Contains(report.Error(), `"open.json"`) && !strings.Contains(report.Error(), "run: chmod 600") {
			t.Fatalf("too-open report lacks remediation: %v", report)
		}
	}
}

// writeBadAccountEntries fills the accounts directory holding the valid
// record at validPath with one entry of each bad kind, plus a non-record
// notes.txt. It returns each bad entry's quoted name with the sentinel its
// skip report must match (nil: any reason).
func writeBadAccountEntries(t *testing.T, validPath string) map[string]error {
	t.Helper()
	dir := filepath.Dir(validPath)
	writeEntry := func(name string, mode fs.FileMode) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(`{"access_token":"fake-stray-token"}`), mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("bad name.json", 0o600)
	writeEntry("open.json", 0o644)
	writeEntry("notes.txt", 0o644)
	if err := os.Symlink(validPath, filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	want := map[string]error{
		`"bad name.json"`: nil,
		`"folder.json"`:   ErrInsecureCredentialPermissions,
		`"link.json"`:     ErrInsecureCredentialPermissions,
		`"open.json"`:     ErrInsecureCredentialPermissions,
	}
	// Root opens a 0000 file, so the unreadable case needs a non-root user,
	// and only root can give a fixture to another user (T-207).
	if os.Geteuid() != 0 {
		writeEntry("locked.json", 0o000)
		want[`"locked.json"`] = fs.ErrPermission
	} else {
		writeEntry("foreign.json", 0o600)
		if err := os.Lchown(filepath.Join(dir, "foreign.json"), 65534, 65534); err != nil {
			t.Fatal(err)
		}
		want[`"foreign.json"`] = ErrInsecureCredentialPermissions
	}
	return want
}

func TestListNamedAccountsRejectsUnsafeAccountsDir(t *testing.T) {
	t.Parallel()
	skipIfNotUnix(t, "symlink and mode checks are Unix-specific")

	tests := []struct {
		name  string
		setup func(t *testing.T, accountsDir string)
	}{
		{
			name: "symlinked accounts dir",
			setup: func(t *testing.T, accountsDir string) {
				target := filepath.Join(t.TempDir(), "real-accounts")
				mustNoErr(t, os.MkdirAll(target, 0o700))
				mustNoErr(t, os.MkdirAll(filepath.Dir(accountsDir), 0o700))
				mustNoErr(t, os.Symlink(target, accountsDir))
			},
		},
		{
			name: "open permissions accounts dir",
			setup: func(t *testing.T, accountsDir string) {
				mustNoErr(t, os.MkdirAll(accountsDir, 0o700))
				mustNoErr(t, os.Chmod(accountsDir, 0o755))
			},
		},
		{
			name: "regular file at accounts dir",
			setup: func(t *testing.T, accountsDir string) {
				mustNoErr(t, os.MkdirAll(filepath.Dir(accountsDir), 0o700))
				mustNoErr(t, os.WriteFile(accountsDir, []byte("not a dir"), 0o600))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := paths.FromEnviron([]string{"XDG_CONFIG_HOME=" + t.TempDir(), "HOME=" + t.TempDir()})
			accountsDir, err := env.AccountsDir()
			mustNoErr(t, err)
			tc.setup(t, accountsDir)
			if _, _, err := ListNamedAccounts(env); !errors.Is(err, ErrInsecureCredentialPermissions) {
				t.Fatalf("ListNamedAccounts(%s) = %v, want ErrInsecureCredentialPermissions", tc.name, err)
			}
		})
	}
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
