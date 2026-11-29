package config

import (
	"strings"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/twitch"
)

// legacyEnvAliases are the environment variables twi honoured before the
// TWI_ prefix existed. They are kept working, but are listed apart from the
// settings table because they are not a naming pattern to extend -- and
// because TWITCH_ACCESS_TOKEN accepts a token without the "oauth:" prefix
// that Twitch IRC requires, and adds it.
var legacyEnvAliases = map[string]func(cfg *Config, value string){
	"TWITCH_USERNAME": func(cfg *Config, v string) { cfg.Twitch.Username = v },
	"TWITCH_ACCESS_TOKEN": func(cfg *Config, v string) {
		cfg.Twitch.OAuthToken = secret.NewSecret(twitch.NormalizeIRCOAuthToken(v))
	},
	"TWITCH_REFRESH_TOKEN": func(cfg *Config, v string) { cfg.Twitch.RefreshToken = secret.NewSecret(v) },
	"TWITCH_CLIENT_ID":     func(cfg *Config, v string) { cfg.Twitch.ClientID = v },
	"TWITCH_CLIENT_SECRET": func(cfg *Config, v string) { cfg.Twitch.ClientSecret = secret.NewSecret(v) },
	"TWITCH_REDIRECT_URL":  func(cfg *Config, v string) { cfg.Twitch.RedirectURL = v },
}

// applyEnv applies every recognized environment variable to cfg.
//
// The legacy aliases are applied first and the TWI_-prefixed settings second,
// which is what decides the winner when a setting is given both ways: the
// modern name is applied last and wins. Blank values are skipped rather than
// clearing a configured value. Within each pass the keys are independent
// settings, so map iteration order cannot change the outcome.
func applyEnv(cfg *Config, environ []string) {
	env := map[string]string{}
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if ok && strings.TrimSpace(value) != "" {
			env[key] = value
		}
	}

	for key, apply := range legacyEnvAliases {
		if value, ok := env[key]; ok {
			apply(cfg, value)
		}
	}
	for key, s := range settingsByEnv {
		if value, ok := env[key]; ok {
			s.apply(cfg, value)
		}
	}
}
