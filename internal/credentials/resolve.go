// Package credentials holds the Identity & Access use cases that sit between
// the cli and the credential store: which credentials a command uses
// (Resolve), what a token rotation writes to the saved record, and the live
// credentials of a chat session (Holder).
//
// Precedence (ADR 0010): an environment or config-file token beats the saved
// record of the default store, which only fills what is unset; config.Load
// has already ranked the environment over the file. A named account's record
// replaces every configured credential except the client secret, which a
// record never holds.
package credentials

import (
	"context"
	"errors"
	"strings"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch"
)

// Source names who owns the effective access token.
type Source int

const (
	// SourceNone means neither the configuration nor a saved record supplies
	// a token.
	SourceNone Source = iota
	// SourceConfigured means an environment or config-file token is in effect,
	// and any saved token is shadowed.
	SourceConfigured
	// SourceStore means a saved record was found and no configured token
	// differs from it, so the store owns the token's rotation: a refresh
	// reloads from it and persists to it.
	SourceStore
)

// Opener opens the credential store of account; an empty account names the
// default store.
type Opener func(account string) (storage.CredentialStore, error)

// genericStoreLabel names a store that does not describe itself.
const genericStoreLabel = "credential store"

// Resolution is how Resolve arrived at the effective credentials: the store
// it read, what it found, and whether a configured token shadows the saved one.
type Resolution struct {
	Source Source
	// Store is the opened store, nil when none could be opened.
	Store storage.CredentialStore
	// Label and Location name the store in status and doctor output.
	Label, Location string
	// Present reports that the store holds a saved record.
	Present bool
	// Record is a copy of the saved record, zero when none was found.
	Record storage.CredentialRecord
	// StoreErr is the open or load failure, kept even when Resolve tolerates it.
	StoreErr error
	// Shadowed reports that a configured token other than the saved one wins.
	Shadowed bool
}

// Resolve returns base with the saved credentials of account applied, and how
// it got there. base is the configured credentials, and shadowing is judged
// against it, so resolving an already-resolved config changes nothing
// (CLI-005).
//
// The default store is optional: on a platform without saved credentials, or
// with an empty store, base is returned unchanged and without an error. A
// named account must open, load and hold a record.
func Resolve(ctx context.Context, base config.TwitchConfig, open Opener, account string) (config.TwitchConfig, Resolution, error) {
	var res Resolution
	record, err := res.load(ctx, open, account)
	if err != nil || !res.Present {
		res.Source = configuredSource(base)
		return base, res, err
	}
	effective := base
	if account != "" {
		effective = withoutAccountCredentials(base)
	}
	res.Record = record.Clone()
	res.Shadowed = savedTokenShadowed(effective.OAuthToken, record.AccessToken)
	res.Source = SourceStore
	if res.Shadowed {
		res.Source = SourceConfigured
	}
	return withRecord(effective, record), res, nil
}

// load opens account's store and reads its record, filling the store fields
// of r. A failure the default store may have is recorded and tolerated.
func (r *Resolution) load(ctx context.Context, open Opener, account string) (storage.CredentialRecord, error) {
	store, err := open(account)
	if store != nil {
		r.describe(store)
	}
	if err != nil {
		return storage.CredentialRecord{}, r.storeFailure(err, account)
	}
	if store == nil {
		if account != "" {
			return storage.CredentialRecord{}, errors.New("named account credential store unavailable")
		}
		return storage.CredentialRecord{}, nil
	}
	record, ok, err := store.LoadCredentials(ctx)
	if err != nil {
		return storage.CredentialRecord{}, r.storeFailure(err, account)
	}
	r.Present = ok
	if account != "" && !ok {
		return storage.CredentialRecord{}, errors.New("named account has no saved credentials; run twi login --account NAME")
	}
	return record, nil
}

// storeFailure records err and returns it, unless it only says the default
// store is unsupported on this platform.
func (r *Resolution) storeFailure(err error, account string) error {
	r.StoreErr = err
	if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) && account == "" {
		return nil
	}
	return err
}

// describe fills the store fields of r from store.
func (r *Resolution) describe(store storage.CredentialStore) {
	r.Store = store
	describer, ok := store.(storage.Describer)
	if !ok {
		r.Label = genericStoreLabel
		r.Location = genericStoreLabel
		return
	}
	r.Label = strings.TrimSpace(describer.Label())
	r.Location = strings.TrimSpace(describer.Location())
}

func configuredSource(c config.TwitchConfig) Source {
	if c.OAuthToken.Present() {
		return SourceConfigured
	}
	return SourceNone
}

// withoutAccountCredentials clears what a named account's record replaces.
// The client secret stays: a record never holds one (ADR 0010).
func withoutAccountCredentials(c config.TwitchConfig) config.TwitchConfig {
	c.Username = ""
	c.OAuthToken = ""
	c.RefreshToken = ""
	c.ClientID = ""
	return c
}

// savedTokenShadowed reports whether a configured token other than the saved
// one takes precedence. The saved token itself, applied to cfg by an earlier
// resolution, does not shadow the record it came from (CLI-005).
func savedTokenShadowed(configured, saved secret.Secret) bool {
	token := twitch.NormalizeIRCOAuthToken(configured.Reveal())
	return saved.Present() && token != "" && token != twitch.NormalizeIRCOAuthToken(saved.Reveal())
}

// withRecord fills each credential c leaves unset from record.
func withRecord(c config.TwitchConfig, record storage.CredentialRecord) config.TwitchConfig {
	if strings.TrimSpace(c.Username) == "" {
		c.Username = strings.TrimSpace(record.Login)
	}
	if !c.OAuthToken.Present() {
		c.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(record.AccessToken.Reveal()))
	}
	if !c.RefreshToken.Present() {
		c.RefreshToken = record.RefreshToken
	}
	if strings.TrimSpace(c.ClientID) == "" {
		c.ClientID = strings.TrimSpace(record.ClientID)
	}
	return c
}
