// Package storagetest holds credential-store test doubles and the
// storage.CredentialStore contract test. Production code must not import it.
package storagetest

import (
	"context"
	"errors"
	"sync"

	"github.com/worxbend/twi/internal/storage"
)

// MemoryCredentialStore is a stateful fake CredentialStore for tests.
type MemoryCredentialStore struct {
	mu        sync.RWMutex
	record    storage.CredentialRecord
	present   bool
	loadErr   error
	saveErr   error
	deleteErr error
	saves     []storage.CredentialRecord
	deletes   int
}

var _ storage.CredentialStore = (*MemoryCredentialStore)(nil)

// NewMemoryCredentialStore returns an empty in-memory credential fake.
func NewMemoryCredentialStore() *MemoryCredentialStore {
	return &MemoryCredentialStore{}
}

// SetCredentials seeds the in-memory credential record.
func (s *MemoryCredentialStore) SetCredentials(record storage.CredentialRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.record = record.Clone()
	s.present = true
}

// SetErrors configures errors returned by load, save, and delete operations.
func (s *MemoryCredentialStore) SetErrors(loadErr, saveErr, deleteErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadErr = loadErr
	s.saveErr = saveErr
	s.deleteErr = deleteErr
}

// SavedRecords returns snapshots of records passed to SaveCredentials.
func (s *MemoryCredentialStore) SavedRecords() []storage.CredentialRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneCredentialRecords(s.saves)
}

// DeleteCount returns the number of successful delete calls.
func (s *MemoryCredentialStore) DeleteCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.deletes
}

func (s *MemoryCredentialStore) LoadCredentials(ctx context.Context) (storage.CredentialRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return storage.CredentialRecord{}, false, err
	}
	if s == nil {
		return storage.CredentialRecord{}, false, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.loadErr != nil {
		return storage.CredentialRecord{}, false, s.loadErr
	}
	return s.record.Clone(), s.present, nil
}

func (s *MemoryCredentialStore) SaveCredentials(ctx context.Context, record storage.CredentialRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return errors.New("save credentials: credential store is not configured")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.record = record.Clone()
	s.present = true
	s.saves = append(s.saves, record.Clone())
	return nil
}

func (s *MemoryCredentialStore) DeleteCredentials(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return s.deleteErr
	}
	s.record = storage.CredentialRecord{}
	s.present = false
	s.deletes++
	return nil
}

// FailingCredentialStore is a fake CredentialStore that returns Err from every
// operation after honoring context cancellation.
type FailingCredentialStore struct {
	Err error
}

var _ storage.CredentialStore = FailingCredentialStore{}

func (s FailingCredentialStore) LoadCredentials(ctx context.Context) (storage.CredentialRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return storage.CredentialRecord{}, false, err
	}
	return storage.CredentialRecord{}, false, s.err()
}

func (s FailingCredentialStore) SaveCredentials(ctx context.Context, _ storage.CredentialRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.err()
}

func (s FailingCredentialStore) DeleteCredentials(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.err()
}

func (s FailingCredentialStore) err() error {
	if s.Err != nil {
		return s.Err
	}
	return errors.New("credential store unavailable")
}

func cloneCredentialRecords(records []storage.CredentialRecord) []storage.CredentialRecord {
	if len(records) == 0 {
		return nil
	}
	clones := make([]storage.CredentialRecord, len(records))
	for i, record := range records {
		clones[i] = record.Clone()
	}
	return clones
}
