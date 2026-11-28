package history

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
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

func ReadCheckpoint(path string) (Checkpoint, error) {
	var c Checkpoint
	if e := checkFile(path, true); e != nil {
		return c, e
	}
	info, e := os.Stat(path)
	if e != nil {
		return c, e
	}
	if info.Size() > 65536 {
		return c, errors.New("cursor file exceeds 64 KiB")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	e = json.Unmarshal(b, &c)
	if e == nil && c.SchemaVersion != 1 {
		e = errors.New("unsupported cursor file version")
	}
	return c, e
}
func WriteCheckpoint(path string, c Checkpoint) error {
	if e := checkFile(path, false); e != nil {
		return e
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".twi-cursor-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		f.Close()
		return e
	}
	if _, e = f.Write(append(b, '\n')); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	dir, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer dir.Close()
	return dir.Sync()
}
