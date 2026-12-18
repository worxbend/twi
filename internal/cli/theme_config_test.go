package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

// T-188: hand-edited custom colors render as the hex color they spell, and a
// value that is not a hex color warns instead of rendering as nothing (or as
// an ANSI index) without a word. config passes the colors through as written;
// the theme package normalizes and judges them.
func TestHandEditedCustomThemeColorsResolveWithoutWarnings(t *testing.T) {
	t.Parallel()
	path := writeThemeConfig(t, `theme_name = "custom"`, `theme_accent = "fff"`, `theme_background = "123456"`)

	var stderr bytes.Buffer
	cfg, ok := parse.LoadSession(nil, config.Overrides{ConfigPath: path}, &stderr)
	if !ok {
		t.Fatalf("parse.LoadSession failed: %s", stderr.String())
	}

	palette := theme.Resolve(cfg.UI.ThemeName, theme.Palette(cfg.UI.ThemeCustom))
	if palette.Accent != "#ffffff" || palette.Background != "#123456" {
		t.Fatalf("accent, background = %q, %q; want %q, %q", palette.Accent, palette.Background, "#ffffff", "#123456")
	}
	if len(cfg.Warnings) != 0 || stderr.Len() != 0 {
		t.Fatalf("Warnings = %q, stderr = %q; want none", cfg.Warnings, stderr.String())
	}
}

func TestSessionCommandsWarnAboutInvalidCustomThemeColors(t *testing.T) {
	t.Parallel()
	path := writeThemeConfig(t, `theme_muted = "blue"`)
	r := newTestRunner(t, "TWI_THEME_BORDER=\x1b[31m")

	run := runCLI(t, r, "chat", "--mock", "--channel", "example", "--config", path)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	const want = "warning: theme_muted is not a hex color (#rgb or #rrggbb); that color is left unstyled\n" +
		"warning: theme_border is not a hex color (#rgb or #rrggbb); that color is left unstyled\n"
	if !strings.Contains(run.stderr, want) {
		t.Fatalf("stderr = %q, want it to contain %q", run.stderr, want)
	}
}

// doctor reports both theme problems config cannot judge on its own: an
// unknown theme_name and a custom color that is not a hex color.
func TestDoctorReportsThemeProblems(t *testing.T) {
	t.Parallel()
	path := writeThemeConfig(t, `theme_name = "bogus"`, `theme_accent = "nope"`)
	r := newTestRunner(t)
	r.doctorReachabilityProbe = func(context.Context, string) error { return nil }

	run := runCLI(t, r, "doctor", "--config", path)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{
		"[warn] config file: theme_accent is not a hex color (#rgb or #rrggbb); that color is left unstyled",
		"unknown: theme=bogus",
	} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("doctor output missing %q:\n%s", want, run.stdout)
		}
	}
}

func writeThemeConfig(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
