package parse

import (
	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
)

// TwitchRedactor redacts the Twitch secrets a loaded config can already carry.
// Login extends the result with With as the handshake learns new secrets.
func TwitchRedactor(cfg config.Config) secret.Redactor {
	return secret.NewRedactor(cfg.Twitch.OAuthToken, cfg.Twitch.RefreshToken, cfg.Twitch.ClientSecret)
}

// RedactErrorText strips terminal controls and redacts credential patterns and
// markers so error text is safe to display.
func RedactErrorText(value string) string {
	return config.RedactDisplayValue(secret.NewRedactor().RedactDisplay(value))
}

// ValidateAccount rejects an invalid --account name. An empty name selects
// the default store.
func ValidateAccount(name string) error {
	if name == "" {
		return nil
	}
	return auth.ValidateAccountName(name)
}
