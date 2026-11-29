package config

import (
	"strings"

	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/theme"
)

// Load returns the effective config. Precedence is flags/overrides > env >
// config file > defaults. environ is the only environment it reads: without
// overrides.ConfigPath, the default config path also comes from environ.
func Load(environ []string, overrides Overrides) (Config, error) {
	return load(environ, overrides, applyFile)
}

// LoadEnvOnly is Load without the config file: defaults, environment and
// overrides only. The path is still resolved so callers can report it.
func LoadEnvOnly(environ []string, overrides Overrides) (Config, error) {
	return load(environ, overrides, nil)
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

func load(environ []string, overrides Overrides, fileStep func(*Config, string) error) (Config, error) {
	cfg := Default()

	path, err := configPath(environ, overrides)
	if err != nil {
		return Config{}, err
	}
	cfg.Path = path

	if fileStep != nil {
		if err := fileStep(&cfg, path); err != nil {
			return Config{}, err
		}
	}
	applyEnv(&cfg, environ)
	if len(overrides.Channels) > 0 {
		cfg.DefaultChannels = normalizeChannels(overrides.Channels)
	}
	applyOverrides(&cfg, overrides)
	cfg.Warnings = append(cfg.Warnings, theme.CustomColorWarnings(cfg.Features.ThemeCustom)...)
	return cfg, nil
}

func applyOverrides(cfg *Config, overrides Overrides) {
	if overrides.DebugLogSet {
		cfg.Debug.Enabled = overrides.DebugLogEnabled
	}
	if strings.TrimSpace(overrides.DebugLogPath) != "" {
		cfg.Debug.LogPath = overrides.DebugLogPath
	}
}

// applyKey applies one `key = value` line from a config file.
// An unrecognized key is ignored, so a config written by a newer twi still
// loads in an older one.
func applyKey(cfg *Config, key, value string) {
	if s, ok := settingsByKey[key]; ok {
		s.apply(cfg, value)
	}
}
