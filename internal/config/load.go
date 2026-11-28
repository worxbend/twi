package config

import "strings"

// Load returns the effective config. Precedence is flags/overrides > env >
// config file > defaults.
func Load(environ []string, overrides Overrides) (Config, error) {
	return load(environ, overrides, applyFile)
}

// LoadEnvOnly is Load without the config file: defaults, environment and
// overrides only. The path is still resolved so callers can report it.
func LoadEnvOnly(environ []string, overrides Overrides) (Config, error) {
	return load(environ, overrides, nil)
}

func load(environ []string, overrides Overrides, fileStep func(*Config, string) error) (Config, error) {
	cfg := Default()

	path := overrides.ConfigPath
	if path == "" {
		defaultPath, err := DefaultPath()
		if err != nil {
			return Config{}, err
		}
		path = defaultPath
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
	cfg.Warnings = append(cfg.Warnings, customThemeColorWarnings(cfg.Features.ThemeCustom)...)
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
