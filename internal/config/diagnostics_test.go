package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// DATA-021: a value its setting cannot parse is reported with where it came
// from, and the setting keeps the value it had before. Diagnostics follow the
// file's line order, then the settings table's order for the environment.
func TestLoadWithDiagnosticsReportsRejectedValues(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "enable_mouse = ture\nsidebar_width = abc\navatar_mode = bogus\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	environ := []string{"TWI_DEBUG_LOG=maybe", "TWI_SCROLLBACK_LIMIT=lots"}

	cfg, diagnostics, err := LoadWithDiagnostics(environ, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("LoadWithDiagnostics: %v", err)
	}

	want := []Diagnostic{
		{Key: "enable_mouse", Source: path + ":1", Value: "ture", Problem: "not true or false; keeping true"},
		{Key: "sidebar_width", Source: path + ":2", Value: "abc", Problem: "not a whole number; keeping 0"},
		{Key: "scrollback_limit", Source: "env:TWI_SCROLLBACK_LIMIT", Value: "lots", Problem: "not a whole number; keeping 2000"},
		{Key: "debug_logging", Source: "env:TWI_DEBUG_LOG", Value: "maybe", Problem: "not true or false; keeping false"},
	}
	if !slices.Equal(diagnostics, want) {
		t.Fatalf("diagnostics =\n%+v\nwant\n%+v", diagnostics, want)
	}
	if !cfg.UI.EnableMouse || cfg.UI.SidebarWidth != 0 || cfg.Chat.ScrollbackLimit != DefaultScrollbackLimit || cfg.Debug.Enabled {
		t.Fatalf("fallbacks not kept: mouse %t, sidebar %d, scrollback %d, debug %t",
			cfg.UI.EnableMouse, cfg.UI.SidebarWidth, cfg.Chat.ScrollbackLimit, cfg.Debug.Enabled)
	}
}

// Every value in the pinned file and environment is valid, so neither
// produces a diagnostic.
func TestLoadWithDiagnosticsHasNoneForValidSettings(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(pinnedConfigFile), 0o600); err != nil {
		t.Fatal(err)
	}

	_, diagnostics, err := LoadWithDiagnostics(pinnedEnviron, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("LoadWithDiagnostics: %v", err)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v, want none", diagnostics)
	}
}

// String is the warning line users read. The value is quoted, so a control
// byte cannot reach the terminal, and redacted when it looks like a
// credential.
func TestDiagnosticString(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		diagnostic Diagnostic
		want       string
	}{
		{
			name:       "file line",
			diagnostic: Diagnostic{Key: "enable_mouse", Source: "/c/config.toml:3", Value: "ture", Problem: "not true or false; keeping true"},
			want:       `/c/config.toml:3: enable_mouse = "ture": not true or false; keeping true`,
		},
		{
			name:       "environment",
			diagnostic: Diagnostic{Key: "sidebar_width", Source: "env:TWI_SIDEBAR_WIDTH", Value: "\x1b[31m", Problem: "not a whole number; keeping 0"},
			want:       `env:TWI_SIDEBAR_WIDTH: sidebar_width = "\x1b[31m": not a whole number; keeping 0`,
		},
		{
			name:       "effective value",
			diagnostic: Diagnostic{Key: "avatar_mode", Value: "https://user:pass@example.com", Problem: "unknown value"},
			want:       `avatar_mode = "[redacted]": unknown value`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.diagnostic.String(); got != tt.want {
				t.Fatalf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}
