package credentials

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

type stubRevoker struct {
	revocation auth.GrantRevocation
	err        error
	got        auth.Credential
	calls      int
	present    bool
	store      Store
}

func (s *stubRevoker) RevokeGrant(ctx context.Context, credential auth.Credential) (auth.GrantRevocation, error) {
	s.calls++
	s.got = credential
	if s.store != nil {
		_, s.present, _ = s.store.LoadCredentials(ctx)
	}
	return s.revocation, s.err
}

func TestSignOutRevokesThenDeletes(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	revoker := &stubRevoker{revocation: auth.GrantRevoked, store: store}
	signOut := SignOut{Store: store, Revoke: revoker}

	removal, err := signOut.Run(context.Background())

	if err != nil || removal.Kind != RemovalRevoked || revoker.calls != 1 || !revoker.present || store.DeleteCount() != 1 {
		t.Fatalf("kind %v err %v calls %d present %t deletes %d",
			removal.Kind, err, revoker.calls, revoker.present, store.DeleteCount())
	}
	if _, present, loadErr := store.LoadCredentials(context.Background()); present || loadErr != nil {
		t.Fatalf("present %t err %v, want deleted", present, loadErr)
	}
	if revoker.got.Client.ID != "saved-client" || revoker.got.Access.Reveal() != "saved-access" {
		t.Fatalf("revoked credential = %+v, want the saved client and access token", revoker.got.Client.ID)
	}
}

func TestSignOutAlreadyInvalidStillDeletes(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	revoker := &stubRevoker{revocation: auth.GrantAlreadyInvalid}
	signOut := SignOut{Store: store, Revoke: revoker}

	removal, err := signOut.Run(context.Background())

	if err != nil || removal.Kind != RemovalAlreadyInvalid || store.DeleteCount() != 1 {
		t.Fatalf("removal %+v err %v deletes %d, want already-invalid and deleted", removal, err, store.DeleteCount())
	}
}

func TestSignOutRevokeFailureStillDeletesAndRedacts(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	revokeErr := errors.New("echo saved-access and client-secret")
	revoker := &stubRevoker{err: revokeErr}
	signOut := SignOut{Store: store, Client: auth.ClientApp{Secret: "client-secret"}, Revoke: revoker}

	removal, err := signOut.Run(context.Background())

	if err != nil || removal.Kind != RemovalUnconfirmed || !errors.Is(removal.Err, revokeErr) || store.DeleteCount() != 1 {
		t.Fatalf("removal %+v err %v deletes %d, want unconfirmed and deleted", removal, err, store.DeleteCount())
	}
	redacted := removal.Redactor.RedactDisplay(removal.Err.Error())
	if strings.Contains(redacted, "saved-access") || strings.Contains(redacted, "client-secret") {
		t.Fatalf("redacted %q, want the access token and client secret removed", redacted)
	}
}

func TestSignOutFillsOnlyAMissingClientID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, recordClientID, want string
	}{
		{name: "saved id wins", recordClientID: "saved-client", want: "saved-client"},
		{name: "blank id uses the configured one", recordClientID: " ", want: "config-client"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := storagetest.NewMemoryCredentialStore()
			record := savedRecord()
			record.ClientID = tt.recordClientID
			store.SetCredentials(record)
			revoker := &stubRevoker{revocation: auth.GrantRevoked}
			signOut := SignOut{
				Store:  store,
				Client: auth.ClientApp{ID: " config-client ", Secret: "client-secret"},
				Revoke: revoker,
			}

			if _, err := signOut.Run(context.Background()); err != nil {
				t.Fatalf("Run error = %v", err)
			}
			gotID := revoker.got.Client.ID
			gotSecret := revoker.got.Client.Secret.Reveal() == "client-secret"
			if gotID != tt.want || !gotSecret {
				t.Fatalf("client id %q secret matched %t, want %q", gotID, gotSecret, tt.want)
			}
		})
	}
}

func TestSignOutNothingSavedDeletesNothing(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	revoker := &stubRevoker{revocation: auth.GrantRevoked}
	signOut := SignOut{Store: store, Revoke: revoker}

	removal, err := signOut.Run(context.Background())

	if err != nil || removal.Kind != RemovalNothingSaved || revoker.calls != 0 || store.DeleteCount() != 0 {
		t.Fatalf("kind %v err %v calls %d deletes %d, want nothing saved",
			removal.Kind, err, revoker.calls, store.DeleteCount())
	}
}

func TestSignOutUnreadableStillDeletes(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	loadErr := errors.New("file mode too open")
	store.SetErrors(loadErr, nil, nil)
	revoker := &stubRevoker{revocation: auth.GrantRevoked}
	signOut := SignOut{Store: store, Revoke: revoker}

	removal, err := signOut.Run(context.Background())

	unreadable := err == nil && removal.Kind == RemovalUnreadable && errors.Is(removal.Err, loadErr)
	if !unreadable || revoker.calls != 0 || store.DeleteCount() != 1 {
		t.Fatalf("kind %v err %v calls %d deletes %d, want unreadable and one delete",
			removal.Kind, err, revoker.calls, store.DeleteCount())
	}
}

func TestSignOutDeleteFailureKeepsTheRecord(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	deleteErr := errors.New("read-only directory")
	store.SetErrors(nil, nil, deleteErr)
	revoker := &stubRevoker{revocation: auth.GrantRevoked}
	signOut := SignOut{Store: store, Revoke: revoker}

	removal, err := signOut.Run(context.Background())

	var failed *DeleteError
	_, present, _ := store.LoadCredentials(context.Background())
	revokedThenFailed := removal.Kind == RemovalRevoked && errors.As(err, &failed) && errors.Is(err, deleteErr)
	if !revokedThenFailed || !present || revoker.calls != 1 {
		t.Fatalf("kind %v err %v present %t calls %d, want a delete failure after the revoke",
			removal.Kind, err, present, revoker.calls)
	}
}

func TestSignOutHoldsTheLockAroundRevokeAndDelete(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	revoker := &stubRevoker{revocation: auth.GrantRevoked, store: store}
	held := false
	signOut := SignOut{Store: store, Revoke: revoker, Lock: func(_ context.Context, action func() error) error {
		held = true
		err := action()
		if revoker.calls != 1 || store.DeleteCount() != 1 {
			t.Errorf("inside the lock: calls %d deletes %d, want both done", revoker.calls, store.DeleteCount())
		}
		return err
	}}

	if _, err := signOut.Run(context.Background()); err != nil || !held {
		t.Fatalf("Run error = %v held %t", err, held)
	}
}

func TestSignOutLockFailureChangesNothing(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	lockErr := errors.New("lock unavailable")
	revoker := &stubRevoker{revocation: auth.GrantRevoked}
	signOut := SignOut{Store: store, Revoke: revoker, Lock: func(context.Context, func() error) error { return lockErr }}

	removal, err := signOut.Run(context.Background())

	_, present, _ := store.LoadCredentials(context.Background())
	unchanged := removal.Kind == 0 && errors.Is(err, lockErr) && present && revoker.calls == 0 && store.DeleteCount() == 0
	if !unchanged {
		t.Fatalf("kind %v err %v present %t calls %d deletes %d, want the lock error and no change",
			removal.Kind, err, present, revoker.calls, store.DeleteCount())
	}
}

func TestSignOutForgetDeletesWithoutRevoking(t *testing.T) {
	t.Parallel()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	revoker := &stubRevoker{revocation: auth.GrantRevoked}
	signOut := SignOut{Store: store, Revoke: revoker}

	removal, err := signOut.Forget(context.Background())

	if err != nil || removal.Kind != RemovalForgotten || revoker.calls != 0 || store.DeleteCount() != 1 {
		t.Fatalf("kind %v err %v calls %d deletes %d, want a delete and no revoke",
			removal.Kind, err, revoker.calls, store.DeleteCount())
	}
}
