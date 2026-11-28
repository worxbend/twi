package config

import (
	"slices"
	"strings"

	"github.com/worxbend/twi/internal/theme"
)

// Problem is a setting whose value is not one the program understands.
type Problem struct {
	// Key names the setting in a config file, e.g. "badge_mode".
	Key string
	// Value is the setting's value exactly as loaded.
	Value string
}

// Validate reports every setting whose value is outside its vocabulary, in
// the order a config file lists the settings.
//
// Load keeps such values, and each consumer falls back to its default, so a
// typo degrades instead of stopping twi. Callers that want to warn about one,
// such as `twi doctor`, ask here rather than repeating the legal sets.
func (c Config) Validate() []Problem {
	var problems []Problem
	for _, s := range settings {
		if s.oneOf == nil {
			continue
		}
		if value := s.oneOf.value(c); !s.oneOf.accepts(value) {
			problems = append(problems, Problem{Key: s.key, Value: value})
		}
	}
	return problems
}

// accepts reports whether value is one of the allowed values, matched
// exactly.
func (c choices) accepts(value string) bool {
	if c.blankOK && strings.TrimSpace(value) == "" {
		return true
	}
	return slices.Contains(c.allowed(), value)
}

// themeNames lists every theme_name value: the presets, then the custom
// palette.
func themeNames() []string {
	return append(theme.PresetNames(), theme.ThemeCustom)
}
