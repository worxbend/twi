package config

import (
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/theme"
)

func TestDefaultConfigValidates(t *testing.T) {
	if problems := Default().Validate(theme.Names()); len(problems) != 0 {
		t.Fatalf("Default().Validate(theme.Names()) = %+v, want no problems", problems)
	}
}

// Every vocabulary setting reports its own key and the value exactly as
// loaded, in the order a config file lists the settings.
func TestValidateReportsEveryUnknownMode(t *testing.T) {
	cfg := Default()
	cfg.UI.AvatarMode = "nonsense-avatar"
	cfg.UI.AnimationMode = "nonsense-animation"
	cfg.UI.ThemeName = "nonsense-theme"
	cfg.UI.StreamStatusMode = "nonsense-status"
	cfg.UI.EmoteAutocompleteMode = "nonsense-emote"
	cfg.UI.MessageLayout = "nonsense-layout"
	cfg.UI.BadgeMode = "nonsense-badge"
	cfg.UI.NotificationBackend = "nonsense-backend"

	want := []Diagnostic{
		{Key: "avatar_mode", Value: "nonsense-avatar", Problem: unknownValue},
		{Key: "animation_mode", Value: "nonsense-animation", Problem: unknownValue},
		{Key: "theme_name", Value: "nonsense-theme", Problem: unknownValue},
		{Key: "stream_status_mode", Value: "nonsense-status", Problem: unknownValue},
		{Key: "emote_autocomplete_mode", Value: "nonsense-emote", Problem: unknownValue},
		{Key: "message_layout", Value: "nonsense-layout", Problem: unknownValue},
		{Key: "badge_mode", Value: "nonsense-badge", Problem: unknownValue},
		{Key: "notification_backend", Value: "nonsense-backend", Problem: unknownValue},
	}
	if got := cfg.Validate(theme.Names()); !slices.Equal(got, want) {
		t.Fatalf("Validate() = %+v, want %+v", got, want)
	}
}

// Validation matches exactly: the renderer normalizes " Grouped " for
// display, but doctor has always called such a value unknown.
func TestValidateMatchesValuesExactly(t *testing.T) {
	cfg := Default()
	cfg.UI.MessageLayout = " Grouped "
	want := []Diagnostic{{Key: "message_layout", Value: " Grouped ", Problem: unknownValue}}
	if got := cfg.Validate(theme.Names()); !slices.Equal(got, want) {
		t.Fatalf("Validate() = %+v, want %+v", got, want)
	}
}

// A blank theme_name falls back to the default theme, so it is not a
// problem; a blank mode elsewhere is.
func TestValidateAcceptsBlankThemeOnly(t *testing.T) {
	cfg := Default()
	cfg.UI.ThemeName = "  "
	cfg.UI.AvatarMode = ""
	want := []Diagnostic{{Key: "avatar_mode", Value: "", Problem: unknownValue}}
	if got := cfg.Validate(theme.Names()); !slices.Equal(got, want) {
		t.Fatalf("Validate() = %+v, want %+v", got, want)
	}
}

// Drift guard: every theme name validation accepts must resolve to a real
// palette, or a config that passes `twi doctor` would silently render the
// default theme.
func TestEveryAcceptedThemeNameResolves(t *testing.T) {
	names := settingsByKey["theme_name"].oneOf.allowed(theme.Names())
	if !slices.Contains(names, theme.ThemeCustom) {
		t.Fatalf("theme_name accepts %q, want it to include %q", names, theme.ThemeCustom)
	}
	for _, name := range names {
		cfg := Default()
		cfg.UI.ThemeName = name
		if problems := cfg.Validate(theme.Names()); len(problems) != 0 {
			t.Errorf("theme_name %q: Validate() = %+v, want no problems", name, problems)
		}
		if _, ok := theme.ResolvePalette(name, theme.Palette{}); !ok {
			t.Errorf("theme_name %q passes validation but does not resolve to a palette", name)
		}
	}
}

// config spells the default theme name itself, because it does not import
// theme; this keeps the copy equal to the preset name theme resolves.
func TestDefaultThemeNameMatchesTheme(t *testing.T) {
	if DefaultThemeName != theme.DefaultThemeName {
		t.Fatalf("config.DefaultThemeName = %q, want theme.DefaultThemeName %q", DefaultThemeName, theme.DefaultThemeName)
	}
}
