package config

import (
	"strings"

	"github.com/worxbend/twi/internal/twitch"
)

// legacyAlias is an environment variable twi honoured before the TWI_ prefix
// existed: the setting it sets, and how its value differs from that
// setting's own spelling, if it does.
type legacyAlias struct {
	key       string
	normalize func(value string) string
}

// legacyEnvAliases are the environment variables twi honoured before the
// TWI_ prefix existed. They are kept working, but are listed apart from the
// settings table because they are not a naming pattern to extend -- and
// because TWITCH_ACCESS_TOKEN accepts a token without the "oauth:" prefix
// that Twitch IRC requires, and adds it.
var legacyEnvAliases = map[string]legacyAlias{
	"TWITCH_USERNAME":      {key: "twitch_username"},
	"TWITCH_ACCESS_TOKEN":  {key: "twitch_oauth_token", normalize: twitch.NormalizeIRCOAuthToken},
	"TWITCH_REFRESH_TOKEN": {key: "twitch_refresh_token"},
	"TWITCH_CLIENT_ID":     {key: "twitch_client_id"},
	"TWITCH_CLIENT_SECRET": {key: "twitch_client_secret"},
	"TWITCH_REDIRECT_URL":  {key: "twitch_redirect_url"},
}

// legacyEnvByKey is legacyEnvAliases indexed by setting key.
var legacyEnvByKey = func() map[string]string {
	byKey := make(map[string]string, len(legacyEnvAliases))
	for name, alias := range legacyEnvAliases {
		byKey[alias.key] = name
	}
	return byKey
}()

// EnvNamesFor returns the environment variables that set the setting key:
// its TWI_ name, then its legacy alias if it has one. It returns nil for a
// key config does not know, so callers that print advice, such as doctor,
// name only variables twi reads.
func EnvNamesFor(key string) []string {
	s, ok := settingsByKey[key]
	if !ok {
		return nil
	}
	names := []string{s.env}
	if legacy, ok := legacyEnvByKey[key]; ok {
		names = append(names, legacy)
	}
	return names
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

	for name, alias := range legacyEnvAliases {
		if value, ok := env[name]; ok {
			settingsByKey[alias.key].apply(cfg, alias.value(value))
		}
	}
	for key, s := range settingsByEnv {
		if value, ok := env[key]; ok {
			s.apply(cfg, value)
		}
	}
}

// value converts a legacy alias's value to its setting's spelling.
func (a legacyAlias) value(raw string) string {
	if a.normalize == nil {
		return raw
	}
	return a.normalize(raw)
}
