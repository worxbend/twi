//go:build !unix

package debuglog

import "os"

// Non-Unix debug log opening does not provide Unix O_NOFOLLOW or exact
// owner-only ACL guarantees; it rejects unsafe paths it can observe before
// and after open. privatefs.OpenNoFollow refuses to open at all on these
// platforms, so this file keeps the best-effort open instead.

// openCreate and openAppend add no flag: this platform has no portable
// no-follow open flag.
func openCreate(path string) (*os.File, error) {
	return os.OpenFile(path, createFlags, fileMode)
}

func openAppend(path string) (*os.File, error) {
	return os.OpenFile(path, appendFlags, 0)
}

// checkBeforeReopen inspects the path first, because without a no-follow flag
// that is the only chance to reject a symlink. It is weaker than the Unix
// guarantee -- the path could change between this check and the open -- which
// is why the opened descriptor is validated afterwards too.
func (l logFile) checkBeforeReopen() error {
	return l.validatePath()
}

// openErrorIsSymlink always reports false: there is no portable errno for
// "refused to follow a symlink" to recognize here.
func openErrorIsSymlink(error) bool { return false }
