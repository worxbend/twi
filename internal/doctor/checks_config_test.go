package doctor

import (
	"context"
	"os"
	"path/filepath"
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
				ReachabilityProbe: func(context.Context) error { return nil },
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
	cfg := config.Default()
	cfg.Features.AvatarMode = "a"
	cfg.Features.AnimationMode = "b"
	cfg.Features.ThemeName = "c"
	cfg.Features.StreamStatusMode = "d"
	cfg.Features.EmoteAutocompleteMode = "e"
	cfg.Features.MessageLayout = "f"
	cfg.Features.BadgeMode = "g"

	check := featureModesCheck(cfg, theme.Names())
	const want = "; unknown: avatar=a, animation=b, theme=c, stream_status=d, " +
		"emote_autocomplete=e, message_layout=f, badge_mode=g"
	if check.Status != StatusWarn || !strings.HasSuffix(check.Detail, want) {
		t.Fatalf("feature modes = %v %q, want a warning ending %q", check.Status, check.Detail, want)
	}
}
