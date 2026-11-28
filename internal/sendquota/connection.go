package sendquota

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"
)

var connectionJournal = journalFile{
	limit:     65536,
	insecure:  "invalid private connection quota journal",
	oversized: "invalid private connection quota journal",
	invalid:   "invalid connection quota journal",
}

// AcquireConnection coordinates normal-account IRC joins and managed authentication attempts.
// Join permits are reserved at the upstream writer boundary, including automatic rejoin.
func AcquireConnection(ctx context.Context, account, kind string, count int) error {
	dir, err := defaultStateDir("connection-quota")
	if err != nil {
		return err
	}
	return AcquireConnectionAt(ctx, dir, account, kind, count)
}
func AcquireConnectionAt(ctx context.Context, dir, account, kind string, count int) error {
	if count < 1 || count > 20 || (kind != "joins" && kind != "auth") {
		return errors.New("invalid IRC connection permit request")
	}
	if err := ensureStateDir(dir, "connection quota directory must be private"); err != nil {
		return err
	}
	hash := sha256.Sum256([]byte(account))
	path := filepath.Join(dir, hex.EncodeToString(hash[:])+"-"+kind)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		release, err := lock(ctx, path+".lock")
		if err != nil {
			return err
		}
		delay, err := reserveConnectionAt(path, count, time.Now().UTC())
		release()
		if err != nil {
			return err
		}
		if delay <= 0 {
			return nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
func reserveConnectionAt(path string, count int, now time.Time) (time.Duration, error) {
	var permits []time.Time
	if err := connectionJournal.read(path, &permits); err != nil {
		return 0, err
	}
	retained := permits[:0]
	for _, at := range permits {
		if now.Sub(at) < 10*time.Second {
			retained = append(retained, at)
		}
	}
	if len(retained)+count > 20 {
		return retained[len(retained)+count-21].Add(10 * time.Second).Sub(now), nil
	}
	for range count {
		retained = append(retained, now)
	}
	data, err := json.Marshal(retained)
	if err != nil {
		return 0, err
	}
	return 0, writeJournal(path, data)
}
