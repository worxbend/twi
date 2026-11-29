package credentials

import (
	"context"
	"errors"
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

func savedRecord() storage.CredentialRecord {
	return storage.CredentialRecord{
		Login: "saved", ClientID: "saved-client",
		AccessToken: secret.NewSecret("saved-access"), RefreshToken: secret.NewSecret("saved-refresh"),
	}
}

// openStore is the Opener for a store that holds record, or nothing when
// record is nil.
func openStore(record *storage.CredentialRecord) Opener {
	store := storagetest.NewMemoryCredentialStore()
	if record != nil {
		store.SetCredentials(*record)
	}
	return func(string) (storage.CredentialStore, error) { return store, nil }
}

// Precedence: a configured token beats the saved record of the default store,
// which fills only what is unset; a named account's record replaces every
// configured credential but the client secret (ADR 0010).
func TestResolvePrecedence(t *testing.T) {
	t.Parallel()
	saved := savedRecord()
	configured := config.TwitchConfig{Username: "env", OAuthToken: "env-access", RefreshToken: "env-refresh", ClientID: "env-client", ClientSecret: "env-secret"}
	tests := []struct {
		name       string
		base       config.TwitchConfig
		record     *storage.CredentialRecord
		account    string
		want       config.TwitchConfig
		wantSource Source
		shadowed   bool
	}{
		{name: "saved record fills an empty config", record: &saved,
			want:       config.TwitchConfig{Username: "saved", OAuthToken: "oauth:saved-access", RefreshToken: "saved-refresh", ClientID: "saved-client"},
			wantSource: SourceStore},
		{name: "configured token shadows the saved one", base: config.TwitchConfig{OAuthToken: "env-access"}, record: &saved,
			want:       config.TwitchConfig{Username: "saved", OAuthToken: "env-access", RefreshToken: "saved-refresh", ClientID: "saved-client"},
			wantSource: SourceConfigured, shadowed: true},
		{name: "configured token equal to the saved one does not shadow it", base: config.TwitchConfig{OAuthToken: "oauth:saved-access"}, record: &saved,
			want:       config.TwitchConfig{Username: "saved", OAuthToken: "oauth:saved-access", RefreshToken: "saved-refresh", ClientID: "saved-client"},
			wantSource: SourceStore},
		{name: "configured credentials without a saved record", base: configured, want: configured, wantSource: SourceConfigured},
		{name: "nothing configured or saved", wantSource: SourceNone},
		{name: "named account replaces configured credentials but the secret", base: configured, record: &saved, account: "work",
			want:       config.TwitchConfig{Username: "saved", OAuthToken: "oauth:saved-access", RefreshToken: "saved-refresh", ClientID: "saved-client", ClientSecret: "env-secret"},
			wantSource: SourceStore},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, res, err := Resolve(context.Background(), tt.base, openStore(tt.record), tt.account)

			if err != nil {
				t.Fatalf("Resolve error = %v", err)
			}
			if got != tt.want {
				t.Errorf("Resolve config = %+v, want %+v", got, tt.want)
			}
			if res.Source != tt.wantSource || res.Shadowed != tt.shadowed || res.Present != (tt.record != nil) {
				t.Errorf("Resolution = source %d shadowed %t present %t, want source %d shadowed %t present %t",
					res.Source, res.Shadowed, res.Present, tt.wantSource, tt.shadowed, tt.record != nil)
			}
		})
	}
}

// CLI-005: resolving an already-resolved config changes nothing, and the
// saved token it applied does not shadow its own record.
func TestResolveIsIdempotent(t *testing.T) {
	t.Parallel()
	saved := savedRecord()
	open := openStore(&saved)
	first, _, err := Resolve(context.Background(), config.TwitchConfig{}, open, "")
	if err != nil {
		t.Fatal(err)
	}

	second, res, err := Resolve(context.Background(), first, open, "")

	if err != nil || second != first || res.Shadowed || res.Source != SourceStore {
		t.Fatalf("second Resolve = %+v shadowed %t source %d, %v; want %+v unshadowed from the store", second, res.Shadowed, res.Source, err, first)
	}
}

// The default store is optional; a named account must open, load and hold a
// record, and never falls back to the configured token.
func TestResolveStoreFailures(t *testing.T) {
	t.Parallel()
	loadErr := errors.New("disk on fire")
	tests := []struct {
		name    string
		open    Opener
		account string
		wantErr bool
		// wantStoreErr is the failure the Resolution must record.
		wantStoreErr error
	}{
		{name: "default store unsupported on this platform",
			open: func(string) (storage.CredentialStore, error) {
				return nil, storage.ErrUnsupportedCredentialFilePlatform
			},
			wantStoreErr: storage.ErrUnsupportedCredentialFilePlatform},
		{name: "default store unavailable", open: func(string) (storage.CredentialStore, error) { return nil, nil }},
		{name: "default store fails to load", open: func(string) (storage.CredentialStore, error) {
			return storagetest.FailingCredentialStore{Err: loadErr}, nil
		}, wantErr: true, wantStoreErr: loadErr},
		{name: "named store unsupported", account: "work",
			open: func(string) (storage.CredentialStore, error) {
				return nil, storage.ErrUnsupportedCredentialFilePlatform
			},
			wantErr: true, wantStoreErr: storage.ErrUnsupportedCredentialFilePlatform},
		{name: "named store unavailable", account: "work", open: func(string) (storage.CredentialStore, error) { return nil, nil }, wantErr: true},
		{name: "named account without a saved record", account: "work", open: openStore(nil), wantErr: true},
	}
	base := config.TwitchConfig{OAuthToken: "env-access"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, res, err := Resolve(context.Background(), base, tt.open, tt.account)

			if (err != nil) != tt.wantErr {
				t.Fatalf("Resolve error = %v, want error %t", err, tt.wantErr)
			}
			if got != base {
				t.Errorf("Resolve config = %+v, want the configured %+v unchanged", got, base)
			}
			if !errors.Is(res.StoreErr, tt.wantStoreErr) || (tt.wantStoreErr == nil && res.StoreErr != nil) {
				t.Errorf("Resolution.StoreErr = %v, want %v", res.StoreErr, tt.wantStoreErr)
			}
		})
	}
}

// describedStore is a store that names itself.
type describedStore struct {
	*storagetest.MemoryCredentialStore
}

func (describedStore) Label() string    { return " credential file " }
func (describedStore) Location() string { return " /private/credentials.json " }

func TestResolveDescribesTheStore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		store         storage.CredentialStore
		label, locate string
	}{
		{name: "described store", store: describedStore{storagetest.NewMemoryCredentialStore()},
			label: "credential file", locate: "/private/credentials.json"},
		{name: "anonymous store", store: storagetest.NewMemoryCredentialStore(),
			label: "credential store", locate: "credential store"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			open := func(string) (storage.CredentialStore, error) { return tt.store, nil }

			_, res, err := Resolve(context.Background(), config.TwitchConfig{}, open, "")

			if err != nil || res.Store != tt.store || res.Label != tt.label || res.Location != tt.locate {
				t.Fatalf("Resolution = store %v label %q location %q, %v; want %q at %q", res.Store, res.Label, res.Location, err, tt.label, tt.locate)
			}
		})
	}
}
