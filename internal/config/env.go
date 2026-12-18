package config

import (
	"maps"
	"slices"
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

// EnvironmentNames returns every environment variable config reads, for help
// text: the TWI_TWITCH_ settings, then the legacy TWITCH_ aliases, then every
// other setting. Each group keeps settings table order; an alias takes the
// place of the setting it sets.
func EnvironmentNames() []string {
	var twitchNames, aliases, others []string
	for _, s := range settings {
		if strings.HasPrefix(s.env, "TWI_TWITCH_") {
			twitchNames = append(twitchNames, s.env)
		} else {
			others = append(others, s.env)
		}
		if alias, ok := legacyEnvByKey[s.key]; ok {
			aliases = append(aliases, alias)
		}
	}
	return slices.Concat(twitchNames, aliases, others)
}

// applyEnv applies every recognized environment variable to cfg and returns
// a Diagnostic for each value a setting rejects.
//
// The legacy aliases are applied first and the TWI_-prefixed settings second,
// which is what decides the winner when a setting is given both ways: the
// modern name is applied last and wins. Blank values are skipped rather than
// clearing a configured value. Each pass runs in a fixed order (aliases by
// name, settings in table order), so diagnostics come out the same way on
// every run.
func applyEnv(cfg *Config, environ []string) []Diagnostic {
	env := map[string]string{}
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if ok && strings.TrimSpace(value) != "" {
			env[key] = value
		}
	}

	var diagnostics []Diagnostic
	apply := func(s setting, value, name string) {
		if diagnostic, rejected := applySetting(cfg, s, value, envSource(name)); rejected {
			diagnostics = append(diagnostics, diagnostic)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(legacyEnvAliases)) {
		if value, ok := env[name]; ok {
			alias := legacyEnvAliases[name]
			apply(settingsByKey[alias.key], alias.value(value), name)
		}
	}
	for _, s := range settings {
		if value, ok := env[s.env]; ok {
			apply(s, value, s.env)
		}
	}
	return diagnostics
}

// value converts a legacy alias's value to its setting's spelling.
func (a legacyAlias) value(raw string) string {
	if a.normalize == nil {
		return raw
	}
	return a.normalize(raw)
}
