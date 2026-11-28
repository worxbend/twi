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
	for _, input := range []string{"#fff", "fff", "#ffffff"} {
		t.Run(input, func(t *testing.T) {
			clearTWIEnv(t)
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			run := runCLI(t, newRunner(), "profile", "set", "custom", "--config", cfgPath, "--accent", input)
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
	clearTWIEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, newRunner(), "profile", "set", "custom", "--config", cfgPath, "--accent", "#+fffff")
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
