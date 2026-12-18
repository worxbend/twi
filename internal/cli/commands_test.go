package cli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/config"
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

// The Environment section of usage lists every variable config reads, so a
// setting added to the config settings table shows up in `twi --help`.
func TestUsageListsEveryEnvironmentVariable(t *testing.T) {
	t.Parallel()
	lines := strings.Split(usage(), "\n")
	for _, name := range config.EnvironmentNames() {
		if !slices.Contains(lines, "  "+name) {
			t.Errorf("usage does not list %s:\n%s", name, usage())
		}
	}
}

// dispatchableCommands is every first argument RunContext dispatches,
// aliases included. It is written out rather than read from the command
// table, so dropping a row fails these tests.
var dispatchableCommands = []string{
	"chat", "produce", "-P", "consume", "-C", "record", "history", "version",
	"completion", "account", "config", "doctor", "login", "logout", "profile", "setup",
}

// CLI-016: usage names every command, and each completion script offers
// every command name except the -P and -C aliases.
func TestUsageAndCompletionNameEveryCommand(t *testing.T) {
	t.Parallel()
	usage := runCLI(t, newTestRunner(t), "--help").stdout
	for _, name := range dispatchableCommands {
		if !strings.Contains(usage, name) {
			t.Errorf("usage does not name %q:\n%s", name, usage)
		}
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		script := runCLI(t, newTestRunner(t), "completion", shell).stdout
		words := strings.Fields(strings.NewReplacer("'", " ", "(", " ", ")", " ").Replace(script))
		for _, name := range dispatchableCommands {
			if !strings.HasPrefix(name, "-") && !slices.Contains(words, name) {
				t.Errorf("%s completion does not offer %q:\n%s", shell, name, script)
			}
		}
	}
}

// CLI-027: every help request exits 0 and writes its text to stdout alone,
// so `twi consume --help | less` shows it.
func TestHelpWritesOnlyStdout(t *testing.T) {
	t.Parallel()
	commandLines := [][]string{
		{"history", "status"}, {"history", "prune"}, {"history", "upgrade"}, {"history", "search"},
		{"config", "show"}, {"config", "path"}, {"profile", "list"}, {"profile", "show"}, {"profile", "set"},
	}
	for _, name := range dispatchableCommands {
		commandLines = append(commandLines, []string{name})
	}
	for _, line := range commandLines {
		for _, help := range []string{"--help", "-h"} {
			args := append(slices.Clone(line), help)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				t.Parallel()
				run := runCLI(t, newTestRunner(t), args...)

				if run.code != 0 || run.stdout == "" || run.stderr != "" {
					t.Fatalf("exit %d, stdout %q, stderr %q; want exit 0 with help on stdout only", run.code, run.stdout, run.stderr)
				}
			})
		}
	}
}

// A flag error still goes to stderr, followed by the usage, and exits 2.
func TestFlagErrorWritesUsageToStderr(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"chat", "--nope"}, {"history", "status", "--nope"}, {"consume", "--nope"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			run := runCLI(t, newTestRunner(t), args...)

			if run.code != 2 || run.stdout != "" || !strings.Contains(run.stderr, "flag provided but not defined: -nope") || !strings.Contains(run.stderr, "Usage") {
				t.Fatalf("exit %d, stdout %q, stderr %q; want exit 2 with the error and usage on stderr", run.code, run.stdout, run.stderr)
			}
		})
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
	{"logout", []string{"logout", "--help"}},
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
