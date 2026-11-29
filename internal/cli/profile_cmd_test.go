package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// profile set accepts exactly the colours the theme parser accepts and saves
// them as #rrggbb, because lipgloss reads a bare "fff" as no colour and a bare
// "123456" as an ANSI index.
func TestProfileSetCustomSavesEveryThemeParserFormAsCanonicalHex(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"#fff", "fff", "#ffffff"} {
		t.Run(input, func(t *testing.T) {
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			run := runCLI(t, newTestRunner(t), "profile", "set", "custom", "--config", cfgPath, "--accent", input)
			if run.code != 0 {
				t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
			}
			data, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			if want := `theme_accent = "#ffffff"`; !strings.Contains(string(data), want) {
				t.Fatalf("persisted config missing %q:\n%s", want, data)
			}
		})
	}
}

func TestProfileSetCustomRejectsColourTheThemeParserRejects(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, newTestRunner(t), "profile", "set", "custom", "--config", cfgPath, "--accent", "#+fffff")
	if run.code != 2 {
		t.Fatalf("Run returned %d, want 2; stdout=%q", run.code, run.stdout)
	}
	if want := `--accent must be a hex color (#rgb or #rrggbb), got "#+fffff"`; !strings.Contains(run.stderr, want) {
		t.Fatalf("stderr = %q, want %q", run.stderr, want)
	}
	if _, err := os.Stat(cfgPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config file stat error = %v, want not exist", err)
	}
}

func TestProfileListMarksActiveTheme(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r, "profile", "list", "--config", cfgPath)
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "> claude") {
		t.Fatalf("profile list output missing active default theme marker:\n%s", run.stdout)
	}
	if !strings.Contains(run.stdout, "custom") {
		t.Fatalf("profile list output missing custom entry:\n%s", run.stdout)
	}
}

func TestProfileShowPrintsResolvedPalette(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r, "profile", "show", "--config", cfgPath)
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"theme_name = claude", "background = #", "accent = #"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("profile show output missing %q:\n%s", want, run.stdout)
		}
	}
}

func TestProfileSetPersistsThemeAndPreservesOtherSettings(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("animation_mode = \"reduced\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	run := runCLI(t, r, "profile", "set", "nord", "--config", cfgPath)
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "theme set to nord") {
		t.Fatalf("profile set output = %q, want confirmation", run.stdout)
	}

	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `theme_name = "nord"`) {
		t.Fatalf("persisted config missing theme_name = nord:\n%s", data)
	}
	if !strings.Contains(string(data), `animation_mode = "reduced"`) {
		t.Fatalf("profile set clobbered unrelated setting animation_mode:\n%s", data)
	}
}

func TestProfileSetCustomAppliesHexFlags(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r,
		"profile", "set", "custom", "--config", cfgPath,
		"--background", "#010101", "--foreground", "#fefefe", "--accent", "#abcdef",
	)
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`theme_name = "custom"`,
		`theme_background = "#010101"`,
		`theme_foreground = "#fefefe"`,
		`theme_accent = "#abcdef"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("persisted config missing %q:\n%s", want, data)
		}
	}
}

func TestProfileSetUnknownThemeRejected(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r, "profile", "set", "not-a-theme", "--config", cfgPath)
	if run.code != 2 {
		t.Fatalf("Run returned %d, want 2; stdout=%q", run.code, run.stdout)
	}
	if !strings.Contains(run.stderr, "unknown theme") {
		t.Fatalf("stderr = %q, want unknown theme message", run.stderr)
	}
}

func TestProfileSetAcceptsFlagsBeforeName(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r, "profile", "set", "--config", cfgPath, "nord")
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `theme_name = "nord"`) {
		t.Fatalf("persisted config missing theme_name = nord:\n%s", data)
	}
}

func TestProfileSetRejectsMalformedHexColor(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r,
		"profile", "set", "custom", "--config", cfgPath,
		"--background", "blue",
	)
	if run.code != 2 {
		t.Fatalf("Run returned %d, want 2; stdout=%q", run.code, run.stdout)
	}
	if !strings.Contains(run.stderr, "--background must be a hex color (#rgb or #rrggbb)") {
		t.Fatalf("stderr = %q, want hex validation message", run.stderr)
	}
	if _, err := os.Stat(cfgPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config file stat error = %v, want not exist", err)
	}
}
