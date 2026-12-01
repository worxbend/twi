package credentials

import (
	"context"
	"strings"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// Revoker ends one saved grant at Twitch. auth.TokenEndpoint implements it.
type Revoker interface {
	RevokeGrant(context.Context, auth.Credential) (auth.GrantRevocation, error)
}

// SignOut removes one store's saved credentials. Run revokes the grant at
// Twitch, then deletes the record. Forget deletes without reading the record
// or contacting Twitch, which is `twi logout --local-only`.
//
// Revocation runs first so a failed delete leaves a dead token, not a live
// one. A failed revocation still deletes: the saved copy is gone, and the
// user is told the token may still work at Twitch. Both run inside Lock, the
// store's credential lock (the one a refresh holds), so a refresh cannot
// rotate the tokens between the read and the delete. A nil Lock runs unlocked.
type SignOut struct {
	Store  Store
	Client auth.ClientApp
	Revoke Revoker
	Lock   func(context.Context, func() error) error
}

// RemovalKind is what a sign-out did about the Twitch grant.
type RemovalKind int

const (
	// RemovalNothingSaved means the store held no record, so nothing was deleted.
	RemovalNothingSaved RemovalKind = iota + 1
	// RemovalRevoked means Twitch confirmed the grant was ended.
	RemovalRevoked
	// RemovalAlreadyInvalid means Twitch reported the grant already dead.
	RemovalAlreadyInvalid
	// RemovalUnreadable means the record could not be read, so it could not
	// be revoked. Err is the read error.
	RemovalUnreadable
	// RemovalUnconfirmed means Twitch did not confirm revocation. Err is the
	// revoke error, and Redactor covers the credential that was sent.
	RemovalUnconfirmed
	// RemovalForgotten means Twitch was not contacted.
	RemovalForgotten
)

// Removal is what Run or Forget did about the grant. A nil error means the
// saved record is gone, except RemovalNothingSaved, which had none. A
// *DeleteError means the record is still there; Kind still says what was
// attempted, so an unreadable record or an unconfirmed revoke is reported
// even though the delete failed.
type Removal struct {
	Kind RemovalKind
	Err  error
	// Redactor redacts Err when Kind is RemovalUnconfirmed. A refusal can
	// echo the token just sent, so print Err only through RedactDisplay.
	Redactor secret.Redactor
}

// DeleteError means the saved record was not deleted. Err is the store error.
type DeleteError struct {
	Err error
}

func (e *DeleteError) Error() string { return e.Err.Error() }

func (e *DeleteError) Unwrap() error { return e.Err }

// Run revokes the saved grant, then deletes the record. A lock failure is
// returned unchanged and changes nothing. A delete failure is a *DeleteError.
func (s SignOut) Run(ctx context.Context) (Removal, error) {
	var removal Removal
	var deleteErr error
	lockErr := s.hold(ctx, func() error {
		removal, deleteErr = s.revokeAndDelete(ctx)
		return nil
	})
	return finishRemoval(removal, deleteErr, lockErr)
}

// Forget deletes the saved record without reading it or revoking it.
func (s SignOut) Forget(ctx context.Context) (Removal, error) {
	var deleteErr error
	lockErr := s.hold(ctx, func() error {
		deleteErr = s.Store.DeleteCredentials(ctx)
		return nil
	})
	return finishRemoval(Removal{Kind: RemovalForgotten}, deleteErr, lockErr)
}

// hold runs action under Lock. The action returns nil so a delete failure
// is not reported as a failure to take the lock: the lock's own error means
// the action did not run.
func (s SignOut) hold(ctx context.Context, action func() error) error {
	if s.Lock == nil {
		return action()
	}
	return s.Lock(ctx, action)
}

func (s SignOut) revokeAndDelete(ctx context.Context) (Removal, error) {
	record, present, err := s.Store.LoadCredentials(ctx)
	if err != nil {
		return Removal{Kind: RemovalUnreadable, Err: err}, s.Store.DeleteCredentials(ctx)
	}
	if !present {
		return Removal{Kind: RemovalNothingSaved}, nil
	}
	return s.endGrant(ctx, record), s.Store.DeleteCredentials(ctx)
}

// endGrant revokes record. A record without a client ID is revoked for the
// configured one: that is the ID chat would use. The configured client secret
// goes with the refresh (ADR 0010: a record never holds one).
func (s SignOut) endGrant(ctx context.Context, record auth.SavedCredential) Removal {
	credential := record.Credential()
	credential.Client.Secret = s.Client.Secret
	if strings.TrimSpace(credential.Client.ID) == "" {
		credential.Client.ID = strings.TrimSpace(s.Client.ID)
	}
	revocation, err := s.Revoke.RevokeGrant(ctx, credential)
	if err != nil {
		return Removal{Kind: RemovalUnconfirmed, Err: err, Redactor: credential.Redactor()}
	}
	if revocation == auth.GrantAlreadyInvalid {
		return Removal{Kind: RemovalAlreadyInvalid}
	}
	return Removal{Kind: RemovalRevoked}
}

func finishRemoval(removal Removal, deleteErr, lockErr error) (Removal, error) {
	if lockErr != nil {
		return Removal{}, lockErr
	}
	if deleteErr != nil {
		return removal, &DeleteError{Err: deleteErr}
	}
	return removal, nil
}
