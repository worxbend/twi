package history

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/worxbend/twi/internal/privatefs"
)

type Checkpoint struct {
	SchemaVersion int       `json:"schema_version"`
	UUID          string    `json:"store_uuid"`
	Position      int64     `json:"position"`
	Fingerprint   string    `json:"fingerprint"`
	Selection     string    `json:"selection,omitempty"`
	Since         time.Time `json:"since"`
	Until         time.Time `json:"until"`
}

// cursorFileLimit is the largest cursor file ReadCheckpoint reads.
const cursorFileLimit = 64 << 10

// ReadCheckpoint reads the cursor file at path. The file is judged by Lstat for
// history's messages, then read without following a symlink, so the file read
// is the file judged.
func ReadCheckpoint(path string) (Checkpoint, error) {
	var c Checkpoint
	if e := CheckFile(path, true); e != nil {
		return c, e
	}
	b, e := historyFiles.ReadFileNoFollow(path, cursorFileLimit)
	if errors.Is(e, privatefs.ErrTooLarge) {
		return c, errors.New("cursor file exceeds 64 KiB")
	}
	if e != nil {
		return c, e
	}
	e = json.Unmarshal(b, &c)
	if e == nil && c.SchemaVersion != 1 {
		e = errors.New("unsupported cursor file version")
	}
	return c, e
}

// WriteCheckpoint atomically replaces the cursor file at path with c, mode
// 0600. It takes no context, so the short write runs to completion.
func WriteCheckpoint(path string, c Checkpoint) error {
	if e := CheckFile(path, false); e != nil {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		return e
	}
	return historyFiles.WriteAtomic(context.Background(), path, append(b, '\n'), 0o600)
}

// historyFiles is the store's private-file rule (ADR 0013). history keeps its
// own user-facing messages, so it composes the policy's single-rule checks.
var historyFiles = privatefs.HistoryPolicy()

// insecureFileError keeps history's user-facing private-file message while
// preserving privatefs.ErrInsecure and LocalFailure() for callers.
type insecureFileError string

func (e insecureFileError) Error() string      { return string(e) }
func (e insecureFileError) Unwrap() error      { return privatefs.ErrInsecure }
func (e insecureFileError) LocalFailure() bool { return true }

// CheckFile reports, with history's messages, whether path is a private
// regular file the user owns. A missing file passes unless required.
func CheckFile(path string, required bool) error {
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) && !required {
		return nil
	}
	if e != nil {
		return e
	}
	switch {
	case historyFiles.CheckFileType(info) != nil:
		return insecureFileError("history path must be a regular file, not a symlink")
	case !privatefs.Owned(info):
		return insecureFileError("history file must belong to current user")
	case historyFiles.CheckFileMode(info.Mode()) != nil:
		return insecureFileError("history file permissions must be private (0600)")
	}
	return nil
}
