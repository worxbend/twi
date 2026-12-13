//go:build unix

package privatefs_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

// verdict is what a policy must say about one fixture.
type verdict int

const (
	accept verdict = iota
	reject         // fails with privatefs.ErrInsecure
)

// contractCase is one fixture checked against both predeclared policies. The
// cases come from the storage, history and sendquota symlink and mode tests
// (SEC-007, ARCH-022, DATA-023); each policy must keep its package's rules.
type contractCase struct {
	name       string
	make       func(t *testing.T, root string) string
	credential verdict
	history    verdict
}

func TestCheckFileContract(t *testing.T) {
	t.Parallel()
	cases := []contractCase{
		{"private file 0600", fileWithMode(0o600), accept, accept},
		{"stricter file 0400", fileWithMode(0o400), accept, accept},
		{"owner-executable file 0700", fileWithMode(0o700), reject, accept},
		{"group-readable file 0640", fileWithMode(0o640), reject, reject},
		{"other-readable file 0604", fileWithMode(0o604), reject, reject},
		{"setuid file", fileWithMode(0o600 | fs.ModeSetuid), reject, accept},
		{"symlink to a private file", symlinkToPrivateFile, reject, reject},
		{"directory at the file path", dirWithMode(0o700), reject, reject},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := tc.make(t, resolvedTempDir(t))
			assertVerdict(t, "credential", privatefs.CredentialPolicy().CheckFile(path, true), tc.credential)
			assertVerdict(t, "history", privatefs.HistoryPolicy().CheckFile(path, true), tc.history)
		})
	}
}

func TestCheckDirContract(t *testing.T) {
	t.Parallel()
	cases := []contractCase{
		{"private directory 0700", dirWithMode(0o700), accept, accept},
		{"stricter directory 0500", dirWithMode(0o500), accept, accept},
		{"group-readable directory 0750", dirWithMode(0o750), reject, reject},
		{"other-readable directory 0705", dirWithMode(0o705), reject, reject},
		{"setgid directory", dirWithMode(0o700 | fs.ModeSetgid), reject, accept},
		{"symlink leaf directory", symlinkToPrivateDir, reject, reject},
		{"regular file at the directory path", fileWithMode(0o600), reject, reject},
		// Storage checks only the leaf. History follows a symlinked ancestor
		// that only the user or root could have placed, and rejects one in a
		// group- or other-writable directory, also at the end of a chain
		// (DATA-035, T-075, ADR 0013).
		{"symlinked ancestor", privateDirUnderSymlinkedAncestor, accept, accept},
		{"symlinked ancestor in a writable directory", privateDirUnderWritableSymlink, accept, reject},
		{"trusted symlink to an untrusted one", privateDirUnderSymlinkChain, accept, reject},
		// A ".." after a directory name in a target would be cleaned away
		// lexically although the kernel resolves that name, maybe through an
		// untrusted symlink; only a leading run of ".." is followed.
		{"absolute target climbing out of an untrusted link", privateDirViaAbsoluteDotDot, accept, reject},
		{"relative target climbing out of an untrusted link", privateDirViaRelativeDotDot, accept, reject},
		{"relative target with only leading ..", privateDirViaLeadingDotDot, accept, accept},
		// Every directory above the leaf must be owned by the user or root and
		// not other-writable unless sticky, so no other user can swap an entry
		// in it after the check. Group write stays allowed (umask 0002 user
		// private groups); ADR 0013 records that risk.
		{"leaf below a 0777 directory", privateDirBelowParentMode(0o777), accept, reject},
		{"leaf below a 1777 sticky directory", privateDirBelowParentMode(0o777 | fs.ModeSticky), accept, accept},
		{"leaf below a 0775 directory", privateDirBelowParentMode(0o775), accept, accept},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := tc.make(t, resolvedTempDir(t))
			assertVerdict(t, "credential", privatefs.CredentialPolicy().CheckDir(path), tc.credential)
			assertVerdict(t, "history", privatefs.HistoryPolicy().CheckDir(path), tc.history)
		})
	}
}

// TestCheckAncestryStopsASymlinkLoop walks a loop the kernel would refuse
// (ELOOP): root/a -> root/b -> root/a. The walk follows trusted targets
// itself, so it must bound the hops.
func TestCheckAncestryStopsASymlinkLoop(t *testing.T) {
	t.Parallel()
	root := resolvedTempDir(t)
	symlinkTo(t, filepath.Join(root, "b"), filepath.Join(root, "a"))
	symlinkTo(t, filepath.Join(root, "a"), filepath.Join(root, "b"))
	assertVerdict(t, "history", privatefs.HistoryPolicy().CheckAncestry(filepath.Join(root, "a")), reject)
}

func TestCheckDirRejectsForeignOwnedAncestor(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("only root can create a directory owned by another user")
	}
	leaf := privateDirBelowParentMode(0o755)(t, resolvedTempDir(t))
	if err := os.Chown(filepath.Dir(leaf), 65534, 65534); err != nil {
		t.Fatalf("chown fixture: %v", err)
	}
	assertVerdict(t, "history", privatefs.HistoryPolicy().CheckDir(leaf), reject)
	assertVerdict(t, "credential", privatefs.CredentialPolicy().CheckDir(leaf), accept)
}

// TestCheckAncestryJudgesTheWorkingDirectory checks relative paths (a relative
// $XDG_STATE_HOME is accepted) from a working directory below a 0777
// directory: the walk must reach the working directory's ancestors. It
// changes the process working directory, so it cannot run in parallel.
func TestCheckAncestryJudgesTheWorkingDirectory(t *testing.T) {
	pub := dirWithMode(0o777)(t, resolvedTempDir(t))
	work := dirNamed(t, pub, "work")
	dirNamed(t, work, "state")
	t.Chdir(work)

	for _, path := range []string{"state", "./state", "../work/state"} {
		assertVerdict(t, path, privatefs.HistoryPolicy().CheckDir(path), reject)
	}
	assertVerdict(t, "credential", privatefs.CredentialPolicy().CheckDir("state"), accept)
}

// TestCheckAncestryRejectsDotDotAfterAName refuses a caller path that cleaning
// would change: "name/.." skips a name the kernel resolves.
func TestCheckAncestryRejectsDotDotAfterAName(t *testing.T) {
	t.Parallel()
	root := realDirWithLeaf(t, resolvedTempDir(t))
	path := filepath.Join(root, "leaf") + "/../leaf"
	assertVerdict(t, "history", privatefs.HistoryPolicy().CheckAncestry(path), reject)
}

// TestCheckAncestryAcceptsSystemLayouts walks the real layouts the rule must
// keep working: /home, Fedora Atomic's /var/home, macOS's /private/var, and
// a test temp dir under the sticky /tmp.
func TestCheckAncestryAcceptsSystemLayouts(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"/home", "/var/home", "/private/var", t.TempDir()} {
		if _, err := os.Lstat(dir); err != nil {
			continue
		}
		if err := privatefs.HistoryPolicy().CheckAncestry(dir); err != nil {
			t.Errorf("CheckAncestry(%s) = %v, want nil", dir, err)
		}
	}
}

func TestCheckFileMissing(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "missing")
	for _, policy := range []privatefs.Policy{privatefs.CredentialPolicy(), privatefs.HistoryPolicy()} {
		if err := policy.CheckFile(path, false); err != nil {
			t.Fatalf("%s CheckFile(missing, optional) = %v, want nil", policy.Label, err)
		}
		if err := policy.CheckFile(path, true); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s CheckFile(missing, required) = %v, want fs.ErrNotExist", policy.Label, err)
		}
	}
}

func TestCheckFileRejectsForeignOwnerWhenRequired(t *testing.T) {
	t.Parallel()
	if os.Geteuid() != 0 {
		t.Skip("only root can create a file owned by another user")
	}
	path := fileWithMode(0o600)(t, resolvedTempDir(t))
	if err := os.Chown(path, 65534, 65534); err != nil {
		t.Fatalf("chown fixture: %v", err)
	}
	assertVerdict(t, "history", privatefs.HistoryPolicy().CheckFile(path, true), reject)
	assertVerdict(t, "credential", privatefs.CredentialPolicy().CheckFile(path, true), reject)
}

// TestCredentialPolicyRequiresTheCurrentUser judges a credential file and its
// directory owned by another user, root included unless the test runs as
// root: the leaf must belong to the effective user (T-207, ADR 0013). Root is
// trusted only as the owner of a directory or symlink above the leaf.
func TestCredentialPolicyRequiresTheCurrentUser(t *testing.T) {
	t.Parallel()
	type ownerCase struct {
		owner string
		uid   uint32
		want  verdict
	}
	euid := uint32(os.Geteuid())
	cases := []ownerCase{
		{"current user", euid, accept},
		{"another user", euid + 1, reject},
	}
	if euid != 0 {
		cases = append(cases, ownerCase{"root", 0, reject})
	}
	policy := privatefs.CredentialPolicy()
	for _, tc := range cases {
		file := infoOwnedBy{mode: 0o600, uid: tc.uid}
		dir := infoOwnedBy{mode: fs.ModeDir | 0o700, uid: tc.uid}
		assertVerdict(t, "file owned by "+tc.owner, policy.CheckFileInfo("/home/u/twi/credentials.json", file), tc.want)
		assertVerdict(t, "directory owned by "+tc.owner, policy.CheckDirInfo("/home/u/twi", dir), tc.want)
	}
}

func TestOwnerErrorsNameTheChownFix(t *testing.T) {
	t.Parallel()
	euid := os.Geteuid()
	foreign := infoOwnedBy{mode: 0o600, uid: uint32(euid) + 1}
	path := "/home/u/twi/credentials.json"
	err := privatefs.CredentialPolicy().CheckFileInfo(path, foreign)
	want := fmt.Sprintf("insecure private file permissions: credential file must belong to the current user; run: sudo chown %d %q", euid, path)
	if !errors.Is(err, privatefs.ErrInsecure) || err.Error() != want {
		t.Fatalf("CheckFileInfo(foreign) = %v, want %q", err, want)
	}
}

func TestPolicyErrorsWrapTheConfiguredSentinel(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("insecure test permissions")
	policy := privatefs.CredentialPolicy()
	policy.Err = sentinel
	path := fileWithMode(0o644)(t, resolvedTempDir(t))

	err := policy.CheckFile(path, true)
	if !errors.Is(err, sentinel) {
		t.Fatalf("CheckFile error = %v, want the configured sentinel", err)
	}
	want := "insecure test permissions: file mode -rw-r--r--; run: chmod 600 " + `"` + path + `"`
	if err.Error() != want {
		t.Fatalf("CheckFile error = %q, want %q", err, want)
	}
}

func TestCheckModesNameTheChmodFix(t *testing.T) {
	t.Parallel()
	dir := dirWithMode(0o755)(t, resolvedTempDir(t))
	err := privatefs.CredentialPolicy().CheckDir(dir)
	want := `directory mode -rwxr-xr-x; run: chmod 700 "` + dir + `"`
	if !errors.Is(err, privatefs.ErrInsecure) || !strings.Contains(err.Error(), want) {
		t.Fatalf("CheckDir 0755 = %v, want ErrInsecure containing %q", err, want)
	}
}

func TestCheckModeTables(t *testing.T) {
	t.Parallel()
	policy := privatefs.CredentialPolicy()
	for _, mode := range []fs.FileMode{0o600, 0o400, 0o200, 0o000} {
		if err := policy.CheckFileMode(mode); err != nil {
			t.Errorf("CheckFileMode(%#o) = %v, want nil", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o700, 0o640, 0o604, 0o666, 0o777, fs.ModeSetuid | 0o600, fs.ModeSetgid | 0o600, fs.ModeSticky | 0o600} {
		if err := policy.CheckFileMode(mode); !errors.Is(err, privatefs.ErrInsecure) {
			t.Errorf("CheckFileMode(%#o) = %v, want ErrInsecure", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o700, 0o500, 0o300, 0o000} {
		if err := policy.CheckDirMode(mode); err != nil {
			t.Errorf("CheckDirMode(%#o) = %v, want nil", mode, err)
		}
	}
	for _, mode := range []fs.FileMode{0o750, 0o705, 0o777, fs.ModeSetuid | 0o700, fs.ModeSetgid | 0o700, fs.ModeSticky | 0o700} {
		if err := policy.CheckDirMode(mode); !errors.Is(err, privatefs.ErrInsecure) {
			t.Errorf("CheckDirMode(%#o) = %v, want ErrInsecure", mode, err)
		}
	}
}

func TestCheckFileTypeIgnoresMode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		make func(t *testing.T, root string) string
		want verdict
	}{
		{"too-open regular file", fileWithMode(0o644), accept},
		{"symlink", symlinkToPrivateFile, reject},
		{"directory", dirWithMode(0o700), reject},
	}
	for _, tc := range tests {
		info, err := os.Lstat(tc.make(t, resolvedTempDir(t)))
		if err != nil {
			t.Fatalf("%s: lstat: %v", tc.name, err)
		}
		assertVerdict(t, tc.name, privatefs.CredentialPolicy().CheckFileType(info), tc.want)
	}
}

func TestCheckReplaceTarget(t *testing.T) {
	t.Parallel()
	policy := privatefs.CredentialPolicy()
	assertVerdict(t, "missing", policy.CheckReplaceTarget(filepath.Join(t.TempDir(), "missing")), accept)
	assertVerdict(t, "too-open file", policy.CheckReplaceTarget(fileWithMode(0o644)(t, resolvedTempDir(t))), accept)
	assertVerdict(t, "symlink", policy.CheckReplaceTarget(symlinkToPrivateFile(t, resolvedTempDir(t))), reject)
	assertVerdict(t, "directory", policy.CheckReplaceTarget(dirWithMode(0o700)(t, resolvedTempDir(t))), reject)
}

func TestEnsureDirCreatesPrivateDirectories(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(resolvedTempDir(t), "a", "b", "twi")
	for _, policy := range []privatefs.Policy{privatefs.CredentialPolicy(), privatefs.HistoryPolicy()} {
		if err := policy.EnsureDir(dir); err != nil {
			t.Fatalf("%s EnsureDir = %v, want nil", policy.Label, err)
		}
		assertPerm(t, dir, 0o700)
	}
}

// TestEnsureDirContract runs EnsureDir on a missing directory below each
// fixture. A policy that rejects the ancestry must create nothing.
func TestEnsureDirContract(t *testing.T) {
	t.Parallel()
	cases := []contractCase{
		{"missing leaf below a trusted symlink", privateDirUnderSymlinkedAncestor, accept, accept},
		{"missing leaf below a symlink in a writable directory", privateDirUnderWritableSymlink, accept, reject},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			policies := []struct {
				name   string
				policy privatefs.Policy
				want   verdict
			}{
				{"credential", privatefs.CredentialPolicy(), tc.credential},
				{"history", privatefs.HistoryPolicy(), tc.history},
			}
			for _, pc := range policies {
				parent := tc.make(t, resolvedTempDir(t))
				dir := filepath.Join(parent, "new")
				assertVerdict(t, pc.name, pc.policy.EnsureDir(dir), pc.want)
				_, err := os.Lstat(dir)
				if created := err == nil; created != (pc.want == accept) {
					t.Fatalf("%s: EnsureDir created the directory = %v, want %v", pc.name, created, pc.want == accept)
				}
			}
		})
	}
}

func TestEnsureDirRejectsUnsafeExistingDirectories(t *testing.T) {
	t.Parallel()
	open := dirWithMode(0o755)(t, resolvedTempDir(t))
	if err := privatefs.CredentialPolicy().EnsureDir(open); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("EnsureDir(0755) = %v, want ErrInsecure", err)
	}
	assertPerm(t, open, 0o755) // an existing directory is judged, never chmodded
	link := symlinkToPrivateDir(t, resolvedTempDir(t))
	if err := privatefs.CredentialPolicy().EnsureDir(link); !errors.Is(err, privatefs.ErrInsecure) {
		t.Fatalf("EnsureDir(symlink) = %v, want ErrInsecure", err)
	}
}

func TestOwnedReportsTheCurrentUser(t *testing.T) {
	t.Parallel()
	info, err := os.Lstat(fileWithMode(0o600)(t, resolvedTempDir(t)))
	if err != nil {
		t.Fatal(err)
	}
	if !privatefs.Owned(info) {
		t.Fatal("Owned(own file) = false, want true")
	}
}

func TestGroupOrOtherReadable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		mode fs.FileMode
		want bool
	}{
		{0o600, false}, {0o700, false}, {0o400, false}, {0o000, false},
		{0o640, true}, {0o604, true}, {0o610, true}, {0o602, true}, {0o777, true},
	}
	for _, tc := range tests {
		if got := privatefs.GroupOrOtherReadable(tc.mode); got != tc.want {
			t.Errorf("GroupOrOtherReadable(%#o) = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

func TestOpenNoFollowRefusesSymlinks(t *testing.T) {
	t.Parallel()
	link := symlinkToPrivateFile(t, resolvedTempDir(t))
	file, err := privatefs.OpenNoFollow(link, os.O_RDONLY, 0)
	if err == nil {
		_ = file.Close()
		t.Fatal("OpenNoFollow(symlink) opened the target")
	}
	if !errors.Is(err, syscall.ELOOP) && !errors.Is(err, syscall.EMLINK) {
		t.Fatalf("OpenNoFollow(symlink) = %v, want ELOOP", err)
	}
}

func TestErrInsecureImplementsLocalFailure(t *testing.T) {
	t.Parallel()
	if got, want := privatefs.ErrInsecure.Error(), "insecure private file permissions"; got != want {
		t.Fatalf("ErrInsecure.Error() = %q, want %q", got, want)
	}
	wrapped := fmt.Errorf("check: %w", privatefs.ErrInsecure)
	if !errors.Is(wrapped, privatefs.ErrInsecure) {
		t.Fatal("wrapped ErrInsecure failed errors.Is")
	}
	var local interface{ LocalFailure() bool }
	if !errors.As(wrapped, &local) || !local.LocalFailure() {
		t.Fatalf("ErrInsecure did not report LocalFailure() == true")
	}
}

func assertVerdict(t *testing.T, who string, err error, want verdict) {
	t.Helper()
	switch want {
	case accept:
		if err != nil {
			t.Fatalf("%s: got %v, want accepted", who, err)
		}
	case reject:
		if !errors.Is(err, privatefs.ErrInsecure) {
			t.Fatalf("%s: got %v, want privatefs.ErrInsecure", who, err)
		}
	}
}

func assertPerm(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("lstat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode = %#o, want %#o", path, got, want)
	}
}
