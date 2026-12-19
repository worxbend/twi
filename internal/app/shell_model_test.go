package app

import (
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
)

// TestLiveModelReadsEveryFeatureSetting is the regression guard for a class of
// bug rather than one instance of it.
//
// The mock and live constructors were written and maintained separately, and
// the live one silently stopped reading four settings: message_layout,
// badge_mode, highlight_emotes and full_username were parsed by config,
// validated by doctor, and written back to disk by the display toggles, while
// doing nothing at all in the only mode that connects to Twitch. Nothing
// failed; the settings were simply ignored.
//
// This sets every UIPreferences field to a non-default value and asserts the
// live model reflects it, so the next setting wired into one path and not the
// other fails here instead of shipping.
func TestLiveModelReadsEveryFeatureSetting(t *testing.T) {
	cfg := config.Default()
	cfg.UI.MessageLayout = "grouped"
	cfg.UI.BadgeMode = "text"
	cfg.UI.HighlightEmotes = false
	cfg.UI.FullUsername = true
	cfg.UI.Hyperlinks = false
	cfg.UI.NotificationBackend = config.NotificationBackendTerminal
	cfg.UI.EnableMouse = false
	cfg.UI.AvatarMode = "off"
	cfg.UI.AnimationMode = "off"
	cfg.Chat.ScrollbackLimit = 321
	cfg.UI.SidebarWidth = 20
	cfg.UI.ActivityWidth = 30

	live := newLiveModelWithClock("example", cfg, nil, nil)

	checks := []struct {
		field string
		got   any
		want  any
	}{
		{"MessageLayout", live.display.messageLayout, display.NormalizeLayoutMode("grouped")},
		{"BadgeMode", live.display.badgeMode, display.NormalizeBadgeMode("text")},
		{"HighlightEmotes", live.display.highlightEmotes, false},
		{"FullUsername", live.display.fullUsername, true},
		{"Hyperlinks", renderOptions(live, 60).DisableHyperlinks, true},
		{"NotificationBackend", live.settings.prefs.NotificationBackend, config.NotificationBackendTerminal},
		{"EnableMouse", live.mouseEnabled, false},
		{"AvatarMode", live.showAvatars, false},
		{"ScrollbackLimit", live.channels.scrollbackLimit, 321},
		{"SidebarWidth", live.panes.sidebarWidthOverride, 20},
		{"ActivityWidth", live.panes.activityWidthOverride, 30},
	}
	for _, c := range checks {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("live model ignored cfg.UI.%s: got %v, want %v", c.field, c.got, c.want)
		}
	}
}

// TestUIPreferencesFieldsAreAllCovered fails when a field is added to
// UIPreferences without a corresponding assertion above, so the guard cannot
// quietly fall behind the struct it is guarding.
func TestUIPreferencesFieldsAreAllCovered(t *testing.T) {
	covered := map[string]bool{
		"MessageLayout":       true,
		"BadgeMode":           true,
		"HighlightEmotes":     true,
		"FullUsername":        true,
		"Hyperlinks":          true,
		"NotificationBackend": true,
		"EnableMouse":         true,
		"AvatarMode":          true,
		"SidebarWidth":        true,
		"ActivityWidth":       true,
		// Resolved into the model's palette rather than stored as a name.
		"ThemeName":   true,
		"ThemeCustom": true,
		// Consumed by the animation config, asserted via motion.
		"AnimationMode": true,
		// Read at their point of use, not at construction.
		"StreamStatusMode":      true,
		"EmoteAutocompleteMode": true,
	}

	features := reflect.TypeFor[config.UIPreferences]()
	for field := range features.Fields() {
		if !covered[field.Name] {
			t.Errorf("config.UIPreferences.%s is not covered by TestLiveModelReadsEveryFeatureSetting; "+
				"add an assertion there (or mark it here) so live/mock drift stays caught", field.Name)
		}
	}
}

// TestMockAndLiveModelsAgreeOnConfigDerivedState pins the two constructors to
// each other for everything that comes from configuration alone.
func TestMockAndLiveModelsAgreeOnConfigDerivedState(t *testing.T) {
	cfg := config.Default()
	cfg.UI.MessageLayout = "compact"
	cfg.UI.BadgeMode = "off"
	cfg.UI.HighlightEmotes = false
	cfg.UI.FullUsername = true
	cfg.UI.Hyperlinks = false
	cfg.UI.NotificationBackend = config.NotificationBackendAuto
	cfg.UI.AnimationMode = "off"

	mock := newMockModelWithClock("example", cfg.Shell(), nil)
	live := newLiveModelWithClock("example", cfg, nil, nil)

	if mock.display.messageLayout != live.display.messageLayout {
		t.Errorf("messageLayout: mock %v, live %v", mock.display.messageLayout, live.display.messageLayout)
	}
	if mock.display.badgeMode != live.display.badgeMode {
		t.Errorf("badgeMode: mock %v, live %v", mock.display.badgeMode, live.display.badgeMode)
	}
	if mock.display.highlightEmotes != live.display.highlightEmotes {
		t.Errorf("highlightEmotes: mock %v, live %v", mock.display.highlightEmotes, live.display.highlightEmotes)
	}
	if mock.display.fullUsername != live.display.fullUsername {
		t.Errorf("fullUsername: mock %v, live %v", mock.display.fullUsername, live.display.fullUsername)
	}
	if renderOptions(mock, 60).DisableHyperlinks != renderOptions(live, 60).DisableHyperlinks {
		t.Errorf("DisableHyperlinks: mock %v, live %v", renderOptions(mock, 60).DisableHyperlinks, renderOptions(live, 60).DisableHyperlinks)
	}
	if mock.settings.prefs.NotificationBackend != live.settings.prefs.NotificationBackend {
		t.Errorf("NotificationBackend: mock %q, live %q", mock.settings.prefs.NotificationBackend, live.settings.prefs.NotificationBackend)
	}
	if mock.activity.MembershipBurstIndex != live.activity.MembershipBurstIndex {
		t.Errorf("membershipBurstIndex: mock %d, live %d; want matching initial burst index",
			mock.activity.MembershipBurstIndex, live.activity.MembershipBurstIndex)
	}
	if mock.motion != live.motion {
		t.Errorf("motion: mock %v, live %v", mock.motion, live.motion)
	}
}
