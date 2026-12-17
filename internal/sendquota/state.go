package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/worxbend/twi/internal/privatefs"
)

// statePolicy is the private-file rule for quota, connection and lease state:
// history's rule (ADR 0013), named for messages. sendquota keeps its own
// user-facing messages and uses the policy's single-rule checks.
var statePolicy = func() privatefs.Policy {
	policy := privatefs.HistoryPolicy()
	policy.Label = "send quota"
	return policy
}()

// journalFile is one private JSON state file: its size limit and the
// message for each rule it can break.
type journalFile struct {
	limit     int64
	insecure  string // not a private regular file of the user
	oversized string // larger than limit
	invalid   string // not valid JSON
}

// localStateError wraps a sendquota state violation with sendquota's stable
// user-facing message while keeping the underlying cause reachable through
// errors.Is and marking the failure as local via LocalFailure.
type localStateError struct {
	message string
	cause   error
}

func (e localStateError) Error() string      { return e.message }
func (e localStateError) Unwrap() error      { return e.cause }
func (e localStateError) LocalFailure() bool { return true }

// read decodes the journal at path into v. A missing journal leaves v as it
// is. The journal is judged by Lstat for the messages, then read without
// following a symlink, so the file read is the file judged.
func (j journalFile) read(path string, v any) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := statePolicy.CheckFileInfo(path, info); err != nil {
		return localStateError{message: j.insecure, cause: err}
	}
	if info.Size() > j.limit {
		return localStateError{message: j.oversized, cause: privatefs.ErrTooLarge}
	}
	data, err := statePolicy.ReadFileNoFollow(path, j.limit)
	if err != nil {
		return j.mapReadError(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return localStateError{message: j.invalid, cause: err}
	}
	return nil
}

func (j journalFile) mapReadError(err error) error {
	switch {
	case errors.Is(err, privatefs.ErrTooLarge):
		return localStateError{message: j.oversized, cause: err}
	case errors.Is(err, privatefs.ErrInsecure):
		return localStateError{message: j.insecure, cause: err}
	default:
		return err
	}
}

// write marshals v as JSON, enforces j.limit, and atomically replaces path.
func (j journalFile) write(path string, v any, capacityMsg string) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if int64(len(data)) > j.limit {
		msg := capacityMsg
		if msg == "" {
			msg = j.oversized
		}
		return localStateError{message: msg, cause: privatefs.ErrTooLarge}
	}
	return writeJournal(path, data)
}

// writeJournal atomically replaces the journal at path with data, mode 0600.
// Callers hold the journal's lock; the write is not cancellable, as before
// privatefs, so a reservation that was decided is recorded.
func writeJournal(path string, data []byte) error {
	return statePolicy.WriteAtomic(context.Background(), path, data, 0o600)
}

// ensureStateDir creates dir if missing, after checking the ancestors it
// would be created under, and checks it: a private directory of the user
// with no untrusted symlink at or above it. insecure is the message for a
// directory that breaks the rule.
func ensureStateDir(dir, insecure string) error {
	if err := keepMessage(statePolicy.CheckCreatable(dir), ancestryMessage); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if err := statePolicy.CheckDirInfo(dir, info); err != nil {
		return localStateError{message: insecure, cause: err}
	}
	return keepMessage(statePolicy.CheckAncestry(dir), ancestryMessage)
}

// ancestryMessage is sendquota's message for an unsafe ancestor directory.
const ancestryMessage = "account state directory must not contain symlinks"

// lock takes the cross-process lock on path, waiting while another holder
// has it until ctx is done. The returned func releases it.
func lock(ctx context.Context, path string) (func(), error) {
	held, err := privatefs.Lock(ctx, path)
	if err != nil {
		return nil, keepMessage(err, "quota lock must be private regular file")
	}
	return func() { _ = held.Unlock() }, nil // closing the file releases the lock anyway
}

// leaseLockHeld reports whether a live process still holds the lease lock at
// path. A missing lock file is not held.
func leaseLockHeld(path string) (bool, error) {
	held, err := privatefs.LockHeld(path)
	return held, keepMessage(err, "invalid private lease lock")
}

// keepMessage replaces a privatefs policy violation with sendquota's message
// while preserving privatefs.ErrInsecure in the error chain and marking the
// error as a local failure; other errors, and nil, pass through.
func keepMessage(err error, message string) error {
	if errors.Is(err, privatefs.ErrInsecure) {
		return localStateError{message: message, cause: err}
	}
	return err
}
