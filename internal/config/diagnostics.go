package config

import (
	"errors"
	"strconv"
)

// Diagnostic is a setting value twi cannot use as written. Loading does not
// stop for one: a value its setting cannot parse leaves the setting as it
// was, and an unknown mode is kept for its consumer to fall back from. The
// commands that start a chat session print each one as a warning, and doctor
// reports them.
type Diagnostic struct {
	// Key names the setting in a config file, e.g. "enable_mouse".
	Key string
	// Source is where the value came from: "<file>:<line>" for a config
	// file line, "env:<NAME>" for an environment variable, or empty for an
	// effective value Config.Validate checked after loading.
	Source string
	// Value is the value exactly as given.
	Value string
	// Problem says what is wrong with it and, for a rejected value, what
	// the setting kept instead.
	Problem string
}

// String renders d as one warning line. The value is quoted, so a control
// byte in it cannot reach the terminal, and redacted when it looks like a
// credential.
func (d Diagnostic) String() string {
	text := d.Key + " = " + quote(RedactDisplayValue(d.Value)) + ": " + d.Problem
	if d.Source == "" {
		return text
	}
	return d.Source + ": " + text
}

// The errors a setting's apply returns for a value it cannot parse.
var (
	errNotBool        = errors.New("not true or false")
	errNotWholeNumber = errors.New("not a whole number")
)

// applySetting applies value, read from source, to cfg. A value s rejects
// leaves s as it was and comes back as a Diagnostic naming what it kept.
func applySetting(cfg *Config, s setting, value, source string) (Diagnostic, bool) {
	err := s.apply(cfg, value)
	if err == nil {
		return Diagnostic{}, false
	}
	return Diagnostic{
		Key:     s.key,
		Source:  source,
		Value:   value,
		Problem: err.Error() + "; keeping " + s.displayValue(*cfg),
	}, true
}

// fileSource names a config file line as a Diagnostic source.
func fileSource(path string, line int) string {
	return RedactDisplayValue(path) + ":" + strconv.Itoa(line)
}

// envSource names an environment variable as a Diagnostic source.
func envSource(name string) string {
	return "env:" + name
}
