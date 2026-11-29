package sendquota

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

var connectionJournal = journalFile{
	limit:     65536,
	insecure:  "invalid private connection quota journal",
	oversized: "invalid private connection quota journal",
	invalid:   "invalid connection quota journal",
}

// ConnectionKind names an IRC connection permit bucket. Its value is part of
// the journal file name.
type ConnectionKind string

const (
	// ConnectionAuth counts managed authentication attempts.
	ConnectionAuth ConnectionKind = "auth"
	// ConnectionJoins counts channel JOINs, automatic rejoins included.
	ConnectionJoins ConnectionKind = "joins"
)

// AcquireConnection forwards to Default().AcquireConnection for callers not
// yet given a Store.
func AcquireConnection(ctx context.Context, account, kind string, count int) error {
	return Default().AcquireConnection(ctx, account, ConnectionKind(kind), count)
}

// AcquireConnection coordinates normal-account IRC joins and managed
// authentication attempts, waiting until count permits of kind are free.
// Join permits are reserved at the upstream writer boundary, including
// automatic rejoin.
func (s *Store) AcquireConnection(ctx context.Context, account string, kind ConnectionKind, count int) error {
	dir, err := s.dir(connectionPermitNamespace)
	if err != nil {
		return err
	}
	if count < 1 || count > 20 || (kind != ConnectionJoins && kind != ConnectionAuth) {
		return errors.New("invalid IRC connection permit request")
	}
	if err := ensureStateDir(dir, "connection quota directory must be private"); err != nil {
		return err
	}
	path := accountJournalPath(dir, account) + "-" + string(kind)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		release, err := lock(ctx, path+".lock")
		if err != nil {
			return err
		}
		delay, err := reserveConnectionAt(path, count, s.clock())
		release()
		if err != nil {
			return err
		}
		if delay <= 0 {
			return nil
		}
		if err := sleepCtx(ctx, delay); err != nil {
			return err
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
