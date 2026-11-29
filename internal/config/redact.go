package config

import (
	"net/url"
	"strings"

	"github.com/worxbend/twi/internal/secret"
)

const redacted = "[redacted]"

// RedactedString renders the effective configuration for `twi config show`,
// with credentials replaced by a redaction marker.
//
// It reports every setting in the table, so a setting cannot be added and
// then be quietly missing from the one command whose job is to say what the
// configuration currently is. Seven settings used to be missing exactly that
// way.
func (c Config) RedactedString() string {
	lines := make([]string, 0, len(settings)+1)
	lines = append(lines, "path = "+quote(RedactDisplayValue(c.Path)))
	for _, s := range settings {
		lines = append(lines, s.key+keyValueSeparator+s.displayValue(c))
	}
	return strings.Join(lines, "\n") + "\n"
}

func redact(value secret.Secret) string {
	if value == "" {
		return ""
	}
	return redacted
}

// RedactDisplayValue returns a safe display representation for user-controlled
// non-secret fields that may still contain credential-shaped query values.
func RedactDisplayValue(value string) string {
	return redactUnsafe(value)
}

func redactUnsafe(value string) string {
	if value == "" {
		return ""
	}
	if containsSecretMarker(value) || containsURLUserInfo(value) {
		return redacted
	}
	return value
}

// containsSecretMarker reports whether a config value looks like it carries a
// credential, so `twi config show` prints a marker instead of the value.
//
// It shares secret's credential-key list with debuglog.containsCredentialMarker
// but not its mode. This one reads config values, where a credential arrives
// as an explicit "key=" or "key:" pair, so it uses secret.MarkerStrict, which
// matches those forms and their hyphenated spellings rather than bare words --
// a bare "authorization" would redact a legitimate setting.
func containsSecretMarker(value string) bool {
	return secret.ContainsCredentialMarker(value, secret.MarkerStrict)
}

func containsURLUserInfo(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	return parsed.User != nil
}
