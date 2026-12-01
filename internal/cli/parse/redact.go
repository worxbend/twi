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

// ValidateAccount rejects an invalid --account name. An empty name selects
// the default store.
func ValidateAccount(name string) error {
	if name == "" {
		return nil
	}
	return auth.ValidateAccountName(name)
}
