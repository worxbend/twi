package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/help goldens from the current output")

func TestHelp(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	run := runCLI(t, r, "--help")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0", run.code)
	}
	for _, want := range []string{"twi chat", "twi setup", "TWI_ENABLE_MOUSE", "TWI_AVATAR_MODE", "TWI_DEBUG_LOG"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("help output missing %q: %q", want, run.stdout)
		}
	}
	if run.stderr != "" {
		t.Fatalf("stderr = %q, want empty", run.stderr)
	}
}

// helpGoldenPins are the command lines whose exit code, stdout and stderr
// are pinned byte for byte in testdata/help: every help text, the usage
// shown for an unknown command, and every completion script.
var helpGoldenPins = []struct {
	name string
	args []string
}{
	{"usage", nil},
	{"help", []string{"help"}},
	{"dash-h", []string{"-h"}},
	{"dash-dash-help", []string{"--help"}},
	{"unknown-command", []string{"nope"}},
	{"chat", []string{"chat", "--help"}},
	{"produce", []string{"produce", "--help"}},
	{"produce-alias", []string{"-P", "--help"}},
	{"consume", []string{"consume", "--help"}},
	{"consume-alias", []string{"-C", "--help"}},
	{"record", []string{"record", "--help"}},
	{"history", []string{"history", "--help"}},
	{"history-status", []string{"history", "status", "--help"}},
	{"history-prune", []string{"history", "prune", "--help"}},
	{"history-upgrade", []string{"history", "upgrade", "--help"}},
	{"history-search", []string{"history", "search", "--help"}},
	{"version", []string{"version", "--help"}},
	{"completion", []string{"completion", "--help"}},
	{"completion-bash", []string{"completion", "bash"}},
	{"completion-zsh", []string{"completion", "zsh"}},
	{"completion-fish", []string{"completion", "fish"}},
	{"account", []string{"account", "--help"}},
	{"config", []string{"config", "--help"}},
	{"config-show", []string{"config", "show", "--help"}},
	{"config-path", []string{"config", "path", "--help"}},
	{"doctor", []string{"doctor", "--help"}},
	{"login", []string{"login", "--help"}},
	{"profile", []string{"profile", "--help"}},
	{"profile-list", []string{"profile", "list", "--help"}},
	{"profile-show", []string{"profile", "show", "--help"}},
	{"profile-set", []string{"profile", "set", "--help"}},
	{"setup", []string{"setup", "--help"}},
}

func TestHelpGolden(t *testing.T) {
	t.Parallel()
	for _, pin := range helpGoldenPins {
		t.Run(pin.name, func(t *testing.T) {
			t.Parallel()
			run := runCLI(t, newTestRunner(t), pin.args...)

			got := fmt.Sprintf("exit %d\n-- stdout --\n%s-- stderr --\n%s", run.code, run.stdout, run.stderr)

			assertGolden(t, filepath.Join("testdata", "help", pin.name+".golden"), got)
		})
	}
}

func assertGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("output differs from %s (run with -update after an intended change)\ngot:\n%s\nwant:\n%s", path, got, want)
	}
}
