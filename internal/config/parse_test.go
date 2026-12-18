package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/privatefs"
)

func TestChannelsListWithSpaceAfterCommaDropsTheHash(t *testing.T) {
	// Regression: `channels = alpha, #beta` is the natural way to write a list,
	// but splitting on commas leaves " #beta" with a leading space. This package
	// used to trim the "#" before the whitespace, so the "#" survived and the
	// channel picker showed "#beta" while every other layer called it "beta".
	got := splitList("alpha, #beta, #Gamma ,, delta")
	want := []string{"alpha", "beta", "Gamma", "delta"}
	if !slices.Equal(got, want) {
		t.Fatalf("splitList = %q, want %q", got, want)
	}
}

func TestLoadStripsInlineCommentsOutsideQuotes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`theme_name = "nord" # dark theme`,
		`twitch_username = "file_user" # the login`,
		`default_channels = "#beta" # hash is data inside quotes`,
		`animation_mode = reduced # unquoted value`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.ThemeName != "nord" {
		t.Fatalf("theme name = %q, want nord", cfg.UI.ThemeName)
	}
	if cfg.Twitch.Username != "file_user" {
		t.Fatalf("username = %q, want file_user", cfg.Twitch.Username)
	}
	if !slices.Equal(cfg.Chat.DefaultChannels, []string{"beta"}) {
		t.Fatalf("channels = %#v, want [beta]", cfg.Chat.DefaultChannels)
	}
	if cfg.UI.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.UI.AnimationMode)
	}
}

func TestLoadSkipsSectionHeaders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := strings.Join([]string{
		`[twitch]`,
		`twitch_username = "file_user"`,
		``,
		`[features] # sections are ignored, keys stay flat`,
		`animation_mode = "reduced"`,
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Twitch.Username != "file_user" {
		t.Fatalf("username = %q, want file_user", cfg.Twitch.Username)
	}
	if cfg.UI.AnimationMode != "reduced" {
		t.Fatalf("animation mode = %q, want reduced", cfg.UI.AnimationMode)
	}
}

func TestLoadBracketListKeepsQuotedCommasTogether(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	content := `default_channels = ["a, b", "c"]` + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a, b", "c"}; !slices.Equal(cfg.Chat.DefaultChannels, want) {
		t.Fatalf("channels = %#v, want %#v", cfg.Chat.DefaultChannels, want)
	}
}

func TestTrimValueRemovesOneQuotePairOnly(t *testing.T) {
	if got := trimValue(`'"value"'`); got != `"value"` {
		t.Fatalf("trimValue = %q, want %q", got, `"value"`)
	}
	if got := trimValue(`["a", "b"]`); got != `"a", "b"` {
		t.Fatalf("trimValue = %q, want list items to keep their quotes", got)
	}
}

// A value read back from the file is the value quote wrote. trimValue used
// to strip the brackets of "[x]" after unquoting it, so a value that looked
// like a list lost them on every rewrite.
func TestQuotedValueRoundTripsThroughCommentStripAndTrim(t *testing.T) {
	for _, value := range []string{"[x]", "[", "x]", "a#b", `a\"b`} {
		if got := trimValue(stripInlineComment(quote(value))); got != value {
			t.Errorf("trimValue(stripInlineComment(quote(%q))) = %q", value, got)
		}
	}
}

// trimValue keeps the brackets of a quoted value, but a channel name cannot
// hold a bracket, so a quoted list in brackets still loads as its channels.
func TestLoadReadsBracketedChannelListQuotedOrNot(t *testing.T) {
	for _, value := range []string{
		`"[alpha, beta]"`, `'[alpha, beta]'`, `"['alpha', 'beta']"`, `[alpha, beta]`, `["alpha", "beta"]`,
	} {
		t.Run(value, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte("default_channels = "+value+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(nil, Overrides{ConfigPath: path})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			channels, err := cfg.Chat.Channels()
			if err != nil {
				t.Fatalf("Channels: %v", err)
			}
			got := make([]string, 0, len(channels))
			for _, channel := range channels {
				got = append(got, channel.String())
			}
			if want := []string{"alpha", "beta"}; !slices.Equal(got, want) {
				t.Fatalf("Channels = %q, want %q", got, want)
			}
		})
	}
}

// A multi-line TOML array used to fail on its second line with "expected
// key = value", which does not say what is wrong.
func TestLoadRejectsMultiLineArray(t *testing.T) {
	for name, content := range map[string]string{
		"open bracket":     "theme_name = \"nord\"\ndefault_channels = [\n  \"alpha\",\n  \"beta\",\n]\n",
		"first item":       "theme_name = \"nord\"\ndefault_channels = [\"alpha\",\n  \"beta\"]\n",
		"trailing comment": "theme_name = \"nord\"\ndefault_channels = [ # channels\n  \"alpha\"]\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(nil, Overrides{ConfigPath: path})
			want := path + ":2: multi-line arrays are not supported; write the list on one line"
			if err == nil || err.Error() != want {
				t.Fatalf("Load error = %v, want %q", err, want)
			}
		})
	}
}

// The flat parser has no tables, so it cannot tell which setting a dotted
// key means. It ignores the line, as it does an unknown key, but warns.
func TestLoadWarnsAboutAndIgnoresDottedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "theme_name = \"nord\"\ntwitch.username = \"nested_user\"\nui.theme_name = \"gruvbox\"\nfuture_setting = \"kept quiet\"\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Twitch.Username != "" || cfg.UI.ThemeName != "nord" {
		t.Fatalf("username %q, theme %q; want the dotted keys ignored", cfg.Twitch.Username, cfg.UI.ThemeName)
	}
	want := []string{
		path + `:2: "twitch.username": nested/dotted keys are not supported; the line is ignored`,
		path + `:3: "ui.theme_name": nested/dotted keys are not supported; the line is ignored`,
	}
	if !slices.Equal(cfg.Warnings, want) {
		t.Fatalf("Warnings = %q, want %q", cfg.Warnings, want)
	}
}

// Regression: quote writes values with strconv.Quote, so a value containing an
// escaped quote before a "#" lands in the file as `"a\" # still value"`. The
// inline-comment stripper used to close the quote at the escaped `\"` and cut
// the value at the real "#", corrupting it on every rewrite.
func TestLoadKeepsEscapedQuoteBeforeHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	username := `a" # still value`
	content := "twitch_username = " + strconv.Quote(username) + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Twitch.Username != username {
		t.Fatalf("Username = %q, want %q", cfg.Twitch.Username, username)
	}
}

func TestSplitListKeepsEscapedQuoteAndCommaInsideQuotes(t *testing.T) {
	got := splitList(`"a\",b", c`)
	want := []string{`a",b`, "c"}
	if !slices.Equal(got, want) {
		t.Fatalf("splitList = %q, want %q", got, want)
	}
}

// writeConfigFileWithMode writes content to dir/config.toml and sets its
// mode explicitly, so the result does not depend on the test's umask.
func writeConfigFileWithMode(t *testing.T, dir, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// SEC-004: a hand-written config.toml is usually created 0644, which exposes
// any credential in it to every local user. Load warns, and never fails, so
// an existing setup keeps working while it is told how to fix the mode.
func TestLoadWarnsWhenConfigWithCredentialsIsGroupOrOtherReadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	tests := []struct {
		name    string
		content string
		mode    os.FileMode
		environ []string
		warns   bool
	}{
		{name: "world-readable client secret", content: `twitch_client_secret = "file-secret"`, mode: 0o644, warns: true},
		{name: "group-readable oauth token", content: `twitch_oauth_token = "file-token"`, mode: 0o640, warns: true},
		{name: "other-readable refresh token", content: `twitch_refresh_token = "file-refresh"`, mode: 0o604, warns: true},
		{name: "private client secret", content: `twitch_client_secret = "file-secret"`, mode: 0o600},
		{name: "world-readable without credentials", content: `default_channels = "alpha"`, mode: 0o644},
		{name: "world-readable empty secret", content: `twitch_client_secret = ""`, mode: 0o644},
		{
			name: "credential from the environment only", content: `default_channels = "alpha"`, mode: 0o644,
			environ: []string{"TWI_TWITCH_CLIENT_SECRET=env-secret"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeConfigFileWithMode(t, t.TempDir(), tt.content, tt.mode)

			cfg, err := Load(tt.environ, Overrides{ConfigPath: path})
			if err != nil {
				t.Fatalf("Load returned error: %v", err)
			}

			var want []string
			if tt.warns {
				want = []string{"config file " + path + " holds credentials but is readable by group/other; run: chmod 600 " + path}
			}
			if !slices.Equal(cfg.Warnings, want) {
				t.Fatalf("Warnings = %q, want %q", cfg.Warnings, want)
			}
		})
	}
}

func TestLoadConfigModeWarningRedactsCredentialShapedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission bits")
	}
	dir := filepath.Join(t.TempDir(), "access_token=leaked")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := writeConfigFileWithMode(t, dir, `twitch_client_secret = "file-secret"`, 0o644)

	cfg, err := Load(nil, Overrides{ConfigPath: path})
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}

	if len(cfg.Warnings) != 1 {
		t.Fatalf("Warnings = %q, want one", cfg.Warnings)
	}
	if strings.Contains(cfg.Warnings[0], "leaked") || !strings.Contains(cfg.Warnings[0], redacted) {
		t.Fatalf("warning = %q, want the path redacted", cfg.Warnings[0])
	}
}

func TestLoadParseErrorRedactsCredentialShapedPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "access_token=leaked")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("malformed_line_without_equals\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := Load(nil, Overrides{ConfigPath: path})
	if err == nil {
		t.Fatal("Load returned nil error for malformed line")
	}
	if strings.Contains(err.Error(), "leaked") || !strings.Contains(err.Error(), redacted) {
		t.Fatalf("parse error = %q, want path redacted", err.Error())
	}
}

func TestLoadRejectsNonRegularAndOversizedConfigFiles(t *testing.T) {
	t.Parallel()
	dirPath := filepath.Join(t.TempDir(), "not-a-file")
	if err := os.Mkdir(dirPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(nil, Overrides{ConfigPath: dirPath}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("Load(dir) = %v, want not a regular file error", err)
	}

	bigPath := filepath.Join(t.TempDir(), "big.toml")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("a"), maxConfigFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(nil, Overrides{ConfigPath: bigPath}); !errors.Is(err, privatefs.ErrTooLarge) {
		t.Fatalf("Load(oversized) = %v, want privatefs.ErrTooLarge", err)
	}
}

func TestLoadFollowsSymlinkAndHandlesLargeLinesUnderLimit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.toml")
	longComment := "# " + strings.Repeat("x", 128*1024) + "\n"
	content := longComment + `twitch_username = "symlink_user"` + "\n"
	if err := os.WriteFile(realPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	target := realPath
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "config.toml")
		if err := os.Symlink(realPath, link); err != nil {
			t.Fatal(err)
		}
		target = link
	}
	cfg, err := Load(nil, Overrides{ConfigPath: target})
	if err != nil {
		t.Fatalf("Load(symlink with 128 KiB line) = %v", err)
	}
	if cfg.Twitch.Username != "symlink_user" {
		t.Fatalf("Username = %q, want symlink_user", cfg.Twitch.Username)
	}
}
