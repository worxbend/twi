package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/theme"
)

// T-188: hand-edited custom colors render as the hex color they spell, and a
// value that is not a hex color warns instead of rendering as nothing (or as
// an ANSI index) without a word.
func TestLoadNormalizesHandEditedCustomThemeColors(t *testing.T) {
	content := strings.Join([]string{
		`theme_name = "custom"`,
		`theme_accent = "fff"`,
		`theme_background = "123456"`,
	}, "\n")
	path := writeConfigFileWithMode(t, t.TempDir(), content, 0o600)

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	palette := theme.Resolve(cfg.Features.ThemeName, cfg.Features.ThemeCustom)
	if palette.Accent != "#ffffff" || palette.Background != "#123456" {
		t.Fatalf("theme.Resolve() accent, background = %q, %q; want %q, %q", palette.Accent, palette.Background, "#ffffff", "#123456")
	}
	if len(cfg.Warnings) != 0 {
		t.Fatalf("Warnings = %q, want none", cfg.Warnings)
	}
}

func TestLoadWarnsAboutInvalidCustomThemeColors(t *testing.T) {
	path := writeConfigFileWithMode(t, t.TempDir(), `theme_muted = "blue"`, 0o600)

	cfg, err := Load([]string{"TWI_THEME_BORDER=\x1b[31m"}, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	want := []string{
		"theme_muted is not a hex color (#rgb or #rrggbb); that color is left unstyled",
		"theme_border is not a hex color (#rgb or #rrggbb); that color is left unstyled",
	}
	if !slices.Equal(cfg.Warnings, want) {
		t.Fatalf("Warnings = %q, want %q", cfg.Warnings, want)
	}
}
