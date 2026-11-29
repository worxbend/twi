package config

import (
	"slices"
	"strings"
)

// unknownValue is the Problem of a value outside its setting's vocabulary.
const unknownValue = "unknown value"

// Validate reports every setting whose value is outside its vocabulary, in
// the order a config file lists the settings, as Diagnostics without a
// Source: it checks the effective value, after file, environment and
// overrides. themeNames lists the legal theme_name values (theme.Names);
// config does not import theme, so the caller passes them.
//
// Load keeps such values, and each consumer falls back to its default, so a
// typo degrades instead of stopping twi. Callers that warn about one, such
// as chat startup and `twi doctor`, ask here rather than repeating the legal
// sets.
func (c Config) Validate(themeNames []string) []Diagnostic {
	var problems []Diagnostic
	for _, s := range settings {
		if s.oneOf == nil {
			continue
		}
		if value := s.oneOf.value(c); !s.oneOf.accepts(value, themeNames) {
			problems = append(problems, Diagnostic{Key: s.key, Value: value, Problem: unknownValue})
		}
	}
	return problems
}

// accepts reports whether value is one of the allowed values, matched
// exactly.
func (c choices) accepts(value string, themeNames []string) bool {
	if c.blankOK && strings.TrimSpace(value) == "" {
		return true
	}
	return slices.Contains(c.allowed(themeNames), value)
}

// fixedChoices adapts a vocabulary that does not depend on the theme names.
func fixedChoices(allowed func() []string) func(themeNames []string) []string {
	return func([]string) []string { return allowed() }
}

// passedThemeNames is the theme_name vocabulary: the names Validate was given.
func passedThemeNames(themeNames []string) []string {
	return themeNames
}
