package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

func TestExplicitAccountOverridesDefaultCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := storagetest.NewMemoryCredentialStore()
	if err := store.SaveCredentials(context.Background(), storage.CredentialRecord{Login: "named", ClientID: "named-client", AccessToken: secret.NewSecret("named-access"), RefreshToken: secret.NewSecret("named-refresh")}); err != nil {
		t.Fatal(err)
	}
	r.newNamedCredentialStore = func(name string) (storage.CredentialStore, error) {
		if name != "work" {
			t.Fatalf("account=%s", name)
		}
		return store, nil
	}
	r.newCredentialStore = func() (storage.CredentialStore, error) {
		t.Fatal("explicit account fell back to default credentials")
		return nil, nil
	}
	if err := r.selectAccount("work"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Twitch = config.TwitchConfig{Username: "default", ClientID: "default-client", OAuthToken: "default-access", RefreshToken: "default-refresh", ClientSecret: "secret"}
	status, err := r.applyStoredCredentials(context.Background(), &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Twitch.Username != "named" || cfg.Twitch.ClientID != "named-client" || !strings.Contains(cfg.Twitch.OAuthToken.Reveal(), "named-access") || cfg.Twitch.RefreshToken != "named-refresh" || status.AccessTokenShadowed {
		t.Fatalf("explicit account did not determine credentials: %s", cfg.RedactedString())
	}
}
func TestMissingExplicitAccountCannotUseEnvironmentToken(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	r.newNamedCredentialStore = func(string) (storage.CredentialStore, error) { return storagetest.NewMemoryCredentialStore(), nil }
	if err := r.selectAccount("missing"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Twitch.OAuthToken = "environment-access"
	if _, err := r.applyStoredCredentials(context.Background(), &cfg); err == nil {
		t.Fatal("missing account silently fell back")
	}
}

func TestExplicitAccountCannotIgnoreUnavailableStore(t *testing.T) {
	t.Parallel()
	for _, storeErr := range []error{nil, storage.ErrUnsupportedCredentialFilePlatform} {
		r := newTestRunner(t)
		r.newNamedCredentialStore = func(string) (storage.CredentialStore, error) { return nil, storeErr }
		if err := r.selectAccount("work"); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.Twitch.OAuthToken = "environment-access"
		if _, err := r.applyStoredCredentials(context.Background(), &cfg); err == nil {
			t.Fatal("explicit account ignored unavailable store")
		}
	}
}

// CLI-005: the saved token that an earlier resolution applied to cfg does not
// shadow the record it came from; only a different configured token does.
func TestApplyStoredCredentialsShadowsOnlyADifferentConfiguredToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		configured   string
		resolveFirst bool
		wantShadowed bool
	}{
		{name: "saved token resolved twice", resolveFirst: true},
		{name: "configured token equals the saved one", configured: "saved-access"},
		{name: "configured token differs from the saved one", configured: "oauth:environment-access", wantShadowed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			store := installMemoryCredentialStore(r)
			if err := store.SaveCredentials(context.Background(), storage.CredentialRecord{Login: "saved", ClientID: "saved-client", AccessToken: secret.NewSecret("saved-access"), RefreshToken: secret.NewSecret("saved-refresh")}); err != nil {
				t.Fatal(err)
			}
			cfg := config.Default()
			cfg.Twitch.OAuthToken = secret.NewSecret(tt.configured)
			if tt.resolveFirst {
				if _, err := r.applyStoredCredentials(context.Background(), &cfg); err != nil {
					t.Fatal(err)
				}
			}

			status, err := r.applyStoredCredentials(context.Background(), &cfg)

			if err != nil || status.AccessTokenShadowed != tt.wantShadowed {
				t.Fatalf("applyStoredCredentials = shadowed %t, %v; want shadowed %t", status.AccessTokenShadowed, err, tt.wantShadowed)
			}
		})
	}
}
