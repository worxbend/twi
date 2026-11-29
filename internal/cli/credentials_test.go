package cli

import (
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
)

func TestRefreshCapabilityWarning(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name string
		cfg  config.TwitchConfig
		want bool
	}{
		{
			// The setup `twi login` produces: refresh token and client ID
			// saved, no secret. A public client refreshes like this, and a
			// confidential one names the secret when Twitch refuses.
			name: "refresh token without secret",
			cfg:  config.TwitchConfig{RefreshToken: "r", ClientID: "c"},
			want: false,
		},
		{
			name: "secret present",
			cfg:  config.TwitchConfig{RefreshToken: "r", ClientID: "c", ClientSecret: "s"},
			want: false,
		},
		{
			// Nothing to redeem, so nothing to warn about.
			name: "no refresh token",
			cfg:  config.TwitchConfig{ClientID: "c"},
			want: false,
		},
		{
			// Without a client ID the refresh token cannot be redeemed at
			// all, so the session ends when the access token expires.
			name: "no client id",
			cfg:  config.TwitchConfig{RefreshToken: "r"},
			want: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := refreshCapabilityWarning(tt.cfg)
			if (got != "") != tt.want {
				t.Fatalf("refreshCapabilityWarning = %q, want warning=%v", got, tt.want)
			}
			if tt.want && !strings.Contains(got, "4 hours") {
				t.Errorf("warning = %q, want it to name the expiry window", got)
			}
		})
	}
}

// The saved record never holds a client secret, so the configured one rides
// along; the saved access token is normalized to the IRC form.
func TestTokenCredentialsFromRecord(t *testing.T) {
	t.Parallel()
	record := storage.CredentialRecord{
		Login:        "saved",
		ClientID:     "saved-client",
		AccessToken:  secret.NewSecret("saved-access"),
		RefreshToken: secret.NewSecret("saved-refresh"),
	}

	got := tokenCredentialsFromRecord(record, "configured-secret")

	want := auth.TokenCredentials{
		Username:     "saved",
		OAuthToken:   "oauth:saved-access",
		RefreshToken: "saved-refresh",
		ClientID:     "saved-client",
		ClientSecret: "configured-secret",
	}
	if got != want {
		t.Fatalf("tokenCredentialsFromRecord = %+v, want %+v", got, want)
	}
}

// TestRefreshCapabilityWarningKeepsSecretsOut guards the obvious hazard: this
// string is printed to a terminal that is often on stream.
func TestRefreshCapabilityWarningKeepsSecretsOut(t *testing.T) {
	t.Parallel()
	got := refreshCapabilityWarning(config.TwitchConfig{
		RefreshToken: "super-secret-refresh",
		ClientID:     "client-id-value",
	})
	for _, secret := range []string{"super-secret-refresh", "client-id-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("warning leaked %q: %q", secret, got)
		}
	}
}

// The warning still printed (no client ID) must not echo the refresh token
// or secret either.
func TestUnredeemableRefreshWarningKeepsSecretsOut(t *testing.T) {
	t.Parallel()
	got := refreshCapabilityWarning(config.TwitchConfig{
		RefreshToken: "super-secret-refresh",
		ClientSecret: "client-secret-value",
	})
	if got == "" {
		t.Fatal("refreshCapabilityWarning = \"\", want a warning without a client ID")
	}
	for _, secret := range []string{"super-secret-refresh", "client-secret-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("warning leaked %q: %q", secret, got)
		}
	}
}
