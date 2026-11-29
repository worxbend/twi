package cli

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/runtimeauth"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

// describedStore is a memory store that names its location, as the file
// store does.
type describedStore struct {
	*storagetest.MemoryCredentialStore
	location string
}

func (s describedStore) Label() string    { return "test store" }
func (s describedStore) Location() string { return s.location }

func TestCredentialLockKeyNamesTheStoreLocation(t *testing.T) {
	t.Parallel()
	described := describedStore{storagetest.NewMemoryCredentialStore(), "/saved/credentials.toml"}
	if got := credentials.LockKey(described); got != "store:/saved/credentials.toml" {
		t.Fatalf("credentials.LockKey(described) = %q", got)
	}
	if got := credentials.LockKey(storagetest.NewMemoryCredentialStore()); got != "" {
		t.Fatalf("credentials.LockKey(unnamed) = %q, want none", got)
	}
}

// A session on the saved token refreshes under its store's lock, the one
// login and logout take.
func TestStoredRuntimeAuthLocksTheStore(t *testing.T) {
	t.Parallel()
	described := describedStore{storagetest.NewMemoryCredentialStore(), "/saved/credentials.toml"}
	var authConfig runtimeauth.Config

	configureStoredRuntimeAuth(&authConfig, config.Default(), credentials.Resolution{Source: credentials.SourceStore, Store: described})

	if authConfig.LockKey != "store:/saved/credentials.toml" {
		t.Fatalf("LockKey = %q, want the store's lock", authConfig.LockKey)
	}
}

// The default lock is runtimeauth's credential lock of the store under the
// runner's state directory: it waits while a refresh holds it.
func TestLockCredentialsWaitsForTheRefreshLock(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	described := describedStore{storagetest.NewMemoryCredentialStore(), "/saved/credentials.toml"}
	held, release := make(chan struct{}), make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- runtimeauth.WithCredentialLock(context.Background(), paths.FromEnviron(r.environ), credentials.LockKey(described), func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	ran := false

	err := r.lockCredentials(ctx, described, func() error { ran = true; return nil })

	close(release)
	if lockErr := <-lockDone; lockErr != nil {
		t.Fatal(lockErr)
	}
	if !errors.Is(err, context.DeadlineExceeded) || ran {
		t.Fatalf("lockCredentials error = %v ran = %t while the lock is held; want it waiting", err, ran)
	}
}

// Logout reads, revokes and deletes inside the store's lock, so a refresh
// cannot rotate the tokens between the read and the delete.
func TestLogoutRevokesAndDeletesInsideTheCredentialLock(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedDefault(r)
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)
	var locked []storage.CredentialStore
	revokesInside, presentAfter := -1, true
	r.lockCredentials = func(_ context.Context, s storage.CredentialStore, action func() error) error {
		locked = append(locked, s)
		err := action()
		revokesInside = len(fake.requests().revokes)
		_, presentAfter, _ = store.LoadCredentials(context.Background())
		return err
	}

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 0 || len(locked) != 1 || locked[0] != storage.CredentialStore(store) || revokesInside != 1 || presentAfter {
		t.Fatalf("exit %d locks %d revokes inside %d present after %t; want one lock around the revoke and the delete", run.code, len(locked), revokesInside, presentAfter)
	}
}

// A lock that cannot be taken changes nothing and exits 7.
func TestLogoutLockFailureKeepsTheCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedDefault(r)
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)
	r.lockCredentials = func(context.Context, storage.CredentialStore, func() error) error {
		return errors.New("lock unavailable")
	}

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if _, present, _ := store.LoadCredentials(context.Background()); run.code != 7 || !present || len(fake.requests().revokes) != 0 {
		t.Fatalf("exit %d present %t revokes %d stderr %q; want 7 with nothing revoked or deleted", run.code, present, len(fake.requests().revokes), run.stderr)
	}
}

// A login saves inside the lock of the store it saves to.
func TestLoginSessionSavesUnderTheStoreLock(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installMemoryCredentialStore(r)
	var locked storage.CredentialStore
	r.lockCredentials = func(_ context.Context, s storage.CredentialStore, action func() error) error {
		locked = s
		return action()
	}

	session, ok := r.loginSession(context.Background(), loginOptions{}, nil, context.WithTimeout)
	if !ok || session.Lock == nil {
		t.Fatalf("loginSession ok %t lock set %t", ok, session.Lock != nil)
	}
	if err := session.Lock(context.Background(), func() error { return nil }); err != nil || locked != storage.CredentialStore(store) {
		t.Fatalf("session lock error = %v, locked the login store %t", err, locked == storage.CredentialStore(store))
	}
}
