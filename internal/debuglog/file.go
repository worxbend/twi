package debuglog

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/worxbend/twi/internal/privatefs"
	"github.com/worxbend/twi/internal/secret"
)

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600

	createFlags = os.O_CREATE | os.O_EXCL | os.O_APPEND | os.O_WRONLY
	appendFlags = os.O_APPEND | os.O_WRONLY
)

// Open creates the parent directory of path when it is missing, opens the log
// file with OpenFile, and returns an enabled Logger that writes to it and
// redacts secrets, with a func that closes the file. An existing parent
// directory is used as it is, and an error creating one is returned as the OS
// gave it.
func Open(path string, secrets []secret.Secret, redactPath func(string) string) (Logger, func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return Logger{}, func() {}, err
	}
	file, err := OpenFile(path, redactPath)
	if err != nil {
		return Logger{}, func() {}, err
	}
	logger := New(file, Options{Enabled: true, Secrets: secrets})
	return logger, func() { _ = file.Close() }, nil
}

// OpenFile creates the debug log, or reopens it for appending if it already
// exists, refusing to write through a symlink at the final path, to anything
// but a regular file, or to a file group or other may access.
//
// The sequence is the same everywhere and is the security-relevant part, so
// it lives here once rather than being written out per platform: create
// exclusively so an attacker cannot have pre-placed the target, tighten the
// mode, and validate through the opened descriptor -- and if the file already
// existed, reopen for append and validate that descriptor too. Validating the
// open file rather than the path is what closes the gap between checking and
// opening.
//
// What differs between platforms is only how much of that a platform can
// enforce, which is supplied by openCreate, openAppend, checkBeforeReopen and
// openErrorIsSymlink in the build-tagged files beside this one.
//
// redactPath makes the path and OS error detail safe to show. When nil, it
// defaults to secret.Redactor{}.RedactDisplay. Policy and open errors pass
// both through it, but an error from inspecting the path after a failed open
// is returned as the OS gave it, so a caller that prints errors still redacts
// the whole message.
func OpenFile(path string, redactPath func(string) string) (*os.File, error) {
	if redactPath == nil {
		redactPath = func(s string) string { return secret.Redactor{}.RedactDisplay(s) }
	}
	target := logFile{path: path, redact: redactPath}
	file, err := openCreate(path)
	if err == nil {
		if err := file.Chmod(fileMode); err != nil {
			return closeWithError(file, target.operationError("set permissions on", err))
		}
		if err := target.validateOpened(file); err != nil {
			return closeWithError(file, err)
		}
		return file, nil
	}
	if !errors.Is(err, os.ErrExist) {
		return nil, target.openError(err)
	}

	// The log already exists, so reopen it for appending. On a platform
	// without a no-follow open flag this is where the path is inspected
	// first; where the flag exists the kernel enforces it and this is a
	// no-op.
	if err := target.checkBeforeReopen(); err != nil {
		return nil, err
	}
	file, err = openAppend(path)
	if err != nil {
		return nil, target.openError(err)
	}
	if err := target.validateOpened(file); err != nil {
		return closeWithError(file, err)
	}
	return file, nil
}

// logFile is a debug-log path together with the redaction its errors use.
type logFile struct {
	path   string
	redact func(string) string
}

func (l logFile) validateOpened(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return l.operationError("stat", err)
	}
	return l.validateInfo(info)
}

func (l logFile) validatePath() error {
	info, err := os.Lstat(l.path)
	if err != nil {
		return err
	}
	return l.validateInfo(info)
}

func (l logFile) validateInfo(info fs.FileInfo) error {
	if info.IsDir() {
		return fmt.Errorf("debug log path is a directory: %s", l.redact(l.path))
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("debug log path must not be a symlink: %s", l.redact(l.path))
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("debug log path is not a regular file: %s", l.redact(l.path))
	}
	if !privatefs.Owned(info) {
		return fmt.Errorf("debug log file must belong to the current user: %s", l.redact(l.path))
	}
	if privatefs.GroupOrOtherReadable(info.Mode()) {
		return fmt.Errorf("debug log file permissions %04o allow group/other access; require private user-only permissions: %s", info.Mode().Perm(), l.redact(l.path))
	}
	return nil
}

func (l logFile) openError(err error) error {
	if err == nil {
		return nil
	}
	if openErrorIsSymlink(err) {
		return fmt.Errorf("debug log path must not be a symlink: %s", l.redact(l.path))
	}
	statErr := l.validatePath()
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	return l.operationError("open", err)
}

func (l logFile) operationError(action string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s debug log file %s: %s", action, l.redact(l.path), l.safeErrorDetail(err))
}

func (l logFile) safeErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	if pathErr, ok := errors.AsType[*os.PathError](err); ok && pathErr.Err != nil {
		return l.redact(pathErr.Err.Error())
	}
	return l.redact(err.Error())
}

func closeWithError(file *os.File, err error) (*os.File, error) {
	if file != nil {
		_ = file.Close()
	}
	return nil, err
}
