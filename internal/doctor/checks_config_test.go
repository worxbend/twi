package doctor

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/theme"
)

// SEC-004: doctor reports a config file that holds credentials but is
// readable by group/other as a warning that names the fix, and keeps a
// private one ok.
func TestDoctorConfigFileCheckWarnsWhenCredentialsAreExposed(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	tests := []struct {
		name       string
		mode       os.FileMode
		wantStatus Status
		wantDetail string
	}{
		{name: "world-readable", mode: 0o644, wantStatus: StatusWarn, wantDetail: "holds credentials but is readable by group/other; run: chmod 600 "},
		{name: "private", mode: 0o600, wantStatus: StatusOK, wantDetail: "(readable)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(`twitch_client_secret = "file-secret"`+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tt.mode); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(nil, config.Overrides{ConfigPath: path})
			if err != nil {
				t.Fatalf("config.Load returned error: %v", err)
			}

			report := RunWithOptions(context.Background(), cfg, Options{
				Environ:           []string{"TERM=xterm-256color"},
				CacheDir:          t.TempDir(),
				ReachabilityProbe: func(context.Context, string) error { return nil },
			})

			check := doctorCheck(t, report, "config file")
			if check.Status != tt.wantStatus || !strings.Contains(check.Detail, tt.wantDetail) {
				t.Fatalf("config file check = (%q, %q), want (%q, containing %q)", check.Status, check.Detail, tt.wantStatus, tt.wantDetail)
			}
			assertDoctorDoesNotLeak(t, report, "file-secret")
		})
	}
}

// TestDoctorNamesEveryUnknownModeWithItsLabel pins the wording users read:
// the short labels, in config-file order, with each value exactly as loaded.
func TestDoctorNamesEveryUnknownModeWithItsLabel(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.UI.AvatarMode = "a"
	cfg.UI.AnimationMode = "b"
	cfg.UI.ThemeName = "c"
	cfg.UI.StreamStatusMode = "d"
	cfg.UI.EmoteAutocompleteMode = "e"
	cfg.UI.MessageLayout = "f"
	cfg.UI.BadgeMode = "g"
	cfg.UI.NotificationBackend = "h"

	check := featureModesCheck(cfg, theme.Names())
	const want = "; unknown: avatar=a, animation=b, theme=c, stream_status=d, " +
		"emote_autocomplete=e, message_layout=f, badge_mode=g, notification_backend=h"
	if check.Status != StatusWarn || !strings.HasSuffix(check.Detail, want) {
		t.Fatalf("feature modes = %v %q, want a warning ending %q", check.Status, check.Detail, want)
	}
}

// DATA-031: every setting key and environment variable doctor tells the user
// to set is one config reads, so renaming a setting cannot leave stale
// advice. It reads the golden report, which holds every scenario's output.
// Keys are the twitch_* and *_mode words; the feature-mode labels such as
// "stream_status" are labels, not keys, and are not matched.
func TestDoctorNamesExistInConfig(t *testing.T) {
	t.Parallel()
	golden, err := os.ReadFile(filepath.Join("testdata", "report.golden"))
	if err != nil {
		t.Fatal(err)
	}
	report := string(golden)

	envNames := regexp.MustCompile(`\b(?:TWI|TWITCH)_[A-Z_]+\b`).FindAllString(report, -1)
	keys := regexp.MustCompile(`\b(?:twitch_[a-z_]+|[a-z_]+_mode)\b`).FindAllString(report, -1)
	if len(envNames) == 0 || len(keys) == 0 {
		t.Fatalf("found %d env names and %d keys in the report; the patterns no longer match it", len(envNames), len(keys))
	}
	for _, name := range envNames {
		if !configReadsEnv(t, name) {
			t.Errorf("doctor names %s, which config does not read", name)
		}
	}
	for _, key := range keys {
		if config.EnvNamesFor(key) == nil {
			t.Errorf("doctor names setting %q, which config does not know", key)
		}
	}
}

// configReadsEnv reports whether setting name changes the loaded config.
// One of "0" and "1" differs from every setting's default, whatever its type.
func configReadsEnv(t *testing.T, name string) bool {
	t.Helper()
	load := func(environ []string) string {
		cfg, err := config.LoadEnvOnly(environ, config.Overrides{ConfigPath: "unused.toml"})
		if err != nil {
			t.Fatalf("LoadEnvOnly(%q): %v", environ, err)
		}
		return cfg.RedactedString()
	}
	base := load(nil)
	return load([]string{name + "=0"}) != base || load([]string{name + "=1"}) != base
}
