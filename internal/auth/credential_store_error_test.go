package auth

import (
	"errors"
	"testing"
)

// A wrapped or joined ErrCredentialStore still matches errors.Is, and it
// reports LocalFailure to callers that cannot import auth.
func TestErrCredentialStoreIsALocalFailure(t *testing.T) {
	err := errors.Join(errors.New("cause"), ErrCredentialStore)

	var local interface{ LocalFailure() bool }
	if !errors.Is(err, ErrCredentialStore) || !errors.As(err, &local) || !local.LocalFailure() {
		t.Fatalf("joined store error %v: Is=%t, LocalFailure reachable=%t", err, errors.Is(err, ErrCredentialStore), local != nil)
	}
	if errors.Is(errors.New(ErrCredentialStore.Error()), ErrCredentialStore) {
		t.Fatal("an error with the same text matched ErrCredentialStore")
	}
}
