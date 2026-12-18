package cli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// SEC-004: `twi chat` and `twi login` print the config mode warning to stderr
// once when config.toml holds credentials but is readable by group/other, and
// stay quiet when the file is private.
func TestSessionCommandsWarnOnceAboutExposedConfigCredentials(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	const warning = "holds credentials but is readable by group/other; run: chmod 600 "
	commands := []struct {
		name string
		args []string
	}{
		{name: "chat", args: []string{"chat", "--mock", "--channel", "example"}},
		{name: "login", args: []string{"login", "--dry-run"}},
	}
	modes := []struct {
		name      string
		mode      os.FileMode
		wantCount int
	}{
		{name: "world-readable", mode: 0o644, wantCount: 1},
		{name: "private", mode: 0o600, wantCount: 0},
	}
	for _, command := range commands {
		for _, mode := range modes {
			t.Run(command.name+"/"+mode.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "config.toml")
				if err := os.WriteFile(path, []byte(`twitch_client_secret = "file-secret"`+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, mode.mode); err != nil {
					t.Fatal(err)
				}

				run := runCLI(t, newTestRunner(t), append(command.args, "--config", path)...)

				if run.code != 0 {
					t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
				}
				if got := strings.Count(run.stderr, warning); got != mode.wantCount {
					t.Fatalf("stderr has %d mode warnings, want %d; stderr=%q", got, mode.wantCount, run.stderr)
				}
				assertOutputDoesNotContain(t, run.stdout+run.stderr, "file-secret")
			})
		}
	}
}

// DATA-021: `twi chat` starts with malformed and unknown setting values, and
// warns once about each on stderr: where a rejected value came from, and the
// unknown mode. It used to say nothing.
func TestSessionCommandsWarnAboutMalformedSettingValues(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("enable_mouse = ture\navatar_mode = bogus\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t, "TWI_SIDEBAR_WIDTH=abc")

	run := runCLI(t, r, "chat", "--mock", "--channel", "example", "--config", path)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	want := "warning: " + path + `:1: enable_mouse = "ture": not true or false; keeping true` + "\n" +
		`warning: env:TWI_SIDEBAR_WIDTH: sidebar_width = "abc": not a whole number; keeping 0` + "\n" +
		`warning: avatar_mode = "bogus": unknown value` + "\n"
	if run.stderr != want {
		t.Fatalf("stderr =\n%q\nwant\n%q", run.stderr, want)
	}
}

// DATA-021: doctor reports a rejected value on the config file line, next to
// the other load warnings.
func TestDoctorReportsMalformedSettingValues(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("enable_mouse = ture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t)
	r.doctorReachabilityProbe = func(context.Context, string) error { return nil }

	run := runCLI(t, r, "doctor", "--config", path)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	want := "[warn] config file: " + path + `:1: enable_mouse = "ture": not true or false; keeping true` + "\n"
	if !strings.Contains(run.stdout, want) {
		t.Fatalf("doctor output missing %q:\n%s", want, run.stdout)
	}
}
