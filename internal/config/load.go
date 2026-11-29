package config

import (
	"strings"

	"github.com/worxbend/twi/internal/paths"
)

// Load returns the effective config. Precedence is flags/overrides > env >
// config file > defaults. environ is the only environment it reads: without
// overrides.ConfigPath, the default config path also comes from environ.
// It drops the diagnostics LoadWithDiagnostics returns.
func Load(environ []string, overrides Overrides) (Config, error) {
	cfg, _, err := LoadWithDiagnostics(environ, overrides)
	return cfg, err
}

// LoadWithDiagnostics is Load that also returns the setting values it could
// not use, from the config file in line order and then the environment in
// settings order. Each such setting keeps the value it had before, so the
// Config is the one Load returns.
func LoadWithDiagnostics(environ []string, overrides Overrides) (Config, []Diagnostic, error) {
	return load(environ, overrides, applyFile)
}

// LoadEnvOnly is Load without the config file: defaults, environment and
// overrides only. The path is still resolved so callers can report it.
func LoadEnvOnly(environ []string, overrides Overrides) (Config, error) {
	cfg, _, err := load(environ, overrides, nil)
	return cfg, err
}

// LoadFileOnly is Load without the environment's settings: defaults, the
// config file and overrides. environ only locates the default config path.
func LoadFileOnly(environ []string, overrides Overrides) (Config, error) {
	path, err := configPath(environ, overrides)
	if err != nil {
		return Config{}, err
	}
	overrides.ConfigPath = path
	return Load(nil, overrides)
}

func configPath(environ []string, overrides Overrides) (string, error) {
	if overrides.ConfigPath != "" {
		return overrides.ConfigPath, nil
	}
	return paths.FromEnviron(environ).ConfigFile()
}

func load(environ []string, overrides Overrides, fileStep func(*Config, string) ([]Diagnostic, error)) (Config, []Diagnostic, error) {
	cfg := Default()

	path, err := configPath(environ, overrides)
	if err != nil {
		return Config{}, nil, err
	}
	cfg.Path = path

	var diagnostics []Diagnostic
	if fileStep != nil {
		if diagnostics, err = fileStep(&cfg, path); err != nil {
			return Config{}, nil, err
		}
	}
	diagnostics = append(diagnostics, applyEnv(&cfg, environ)...)
	if len(overrides.Channels) > 0 {
		cfg.Chat.DefaultChannels = normalizeChannels(overrides.Channels)
	}
	applyOverrides(&cfg, overrides)
	return cfg, diagnostics, nil
}

func applyOverrides(cfg *Config, overrides Overrides) {
	if overrides.DebugLogSet {
		cfg.Debug.Enabled = overrides.DebugLogEnabled
	}
	if strings.TrimSpace(overrides.DebugLogPath) != "" {
		cfg.Debug.LogPath = overrides.DebugLogPath
	}
}
