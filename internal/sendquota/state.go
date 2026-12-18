package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/worxbend/twi/internal/privatefs"
)

// statePolicy is the private-file rule for quota, connection and lease state:
// the state rule (ADR 0013), named for messages. sendquota keeps its own
// user-facing messages and uses the policy's single-rule checks.
var statePolicy = func() privatefs.Policy {
	policy := privatefs.StatePolicy()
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

// stateFile is a journal or lock file in a state directory held open, so
// every read, write and lock lands in the directory that was judged.
type stateFile struct {
	dir  *privatefs.Dir
	name string
}

// sibling is the state file next to f whose name adds suffix, such as the
// ".lock" that guards a journal.
func (f stateFile) sibling(suffix string) stateFile { return stateFile{f.dir, f.name + suffix} }

// read decodes the journal f into v. A missing journal leaves v as it is.
// privatefs.Dir judges the journal and reads it without following a symlink,
// so the file read is the file judged.
func (j journalFile) read(f stateFile, v any) error {
	data, err := f.dir.ReadFile(f.name, j.limit)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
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

// write marshals v as JSON, enforces j.limit, and atomically replaces f.
func (j journalFile) write(f stateFile, v any, capacityMsg string) error {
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
	return writeJournal(f, data)
}

// writeJournal atomically replaces the journal f with data, mode 0600.
// Callers hold the journal's lock; the write is not cancellable, as before
// privatefs, so a reservation that was decided is recorded.
func writeJournal(f stateFile, data []byte) error {
	return f.dir.WriteAtomic(context.Background(), f.name, data, 0o600)
}

// openStateDir creates dir if missing, after checking the ancestors it would
// be created under, checks it and holds it open: a private directory of the
// user with no untrusted symlink at or above it. insecure is the message for
// a directory that breaks the rule.
func openStateDir(dir, insecure string) (*privatefs.Dir, error) {
	if err := keepMessage(statePolicy.CheckCreatable(dir), ancestryMessage); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	leaf := statePolicy
	leaf.CheckAncestors = false // walked next, for ancestryMessage
	held, err := privatefs.OpenDir(leaf, dir)
	if err != nil {
		return nil, keepMessage(err, insecure)
	}
	if err := keepMessage(statePolicy.CheckAncestry(dir), ancestryMessage); err != nil {
		_ = held.Close()
		return nil, err
	}
	return held, nil
}

// ancestryMessage is sendquota's message for an unsafe ancestor directory.
const ancestryMessage = "account state directory must not contain symlinks"

// lock takes the cross-process lock on f, waiting while another holder has
// it until ctx is done. The returned func releases it.
func lock(ctx context.Context, f stateFile) (func(), error) {
	held, err := f.dir.Lock(ctx, f.name)
	if err != nil {
		return nil, keepMessage(err, "quota lock must be private regular file")
	}
	return func() { _ = held.Unlock() }, nil // closing the file releases the lock anyway
}

// leaseLockHeld reports whether a live process still holds the lease lock f.
// A missing lock file is not held.
func leaseLockHeld(f stateFile) (bool, error) {
	held, err := f.dir.LockHeld(f.name)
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
