package display

import (
	"slices"
	"testing"
)

// Each list is what config validation accepts, and each Normalize is what the
// renderer actually draws. A listed mode that normalized to the default would
// pass validation and then silently render as something else.
func TestListedLayoutModesNormalizeToThemselves(t *testing.T) {
	for _, mode := range LayoutModes() {
		if got := NormalizeLayoutMode(mode); string(got) != mode {
			t.Errorf("NormalizeLayoutMode(%q) = %q, want the listed mode back", mode, got)
		}
	}
}

func TestListedBadgeModesNormalizeToThemselves(t *testing.T) {
	for _, mode := range BadgeModes() {
		if got := NormalizeBadgeMode(mode); string(got) != mode {
			t.Errorf("NormalizeBadgeMode(%q) = %q, want the listed mode back", mode, got)
		}
	}
}

func TestNormalizeFallsBackToTheDefault(t *testing.T) {
	for _, in := range []string{"", "nonsense"} {
		if got := NormalizeLayoutMode(in); got != DefaultLayoutMode {
			t.Errorf("NormalizeLayoutMode(%q) = %q, want %q", in, got, DefaultLayoutMode)
		}
		if got := NormalizeBadgeMode(in); got != DefaultBadgeMode {
			t.Errorf("NormalizeBadgeMode(%q) = %q, want %q", in, got, DefaultBadgeMode)
		}
	}
}

func TestMotionModesListEveryModeOnce(t *testing.T) {
	want := []string{string(MotionOff), string(MotionReduced), string(MotionFast)}
	if got := MotionModes(); !slices.Equal(got, want) {
		t.Fatalf("MotionModes() = %q, want %q", got, want)
	}
}

func TestDefaultsAreListedModes(t *testing.T) {
	if !slices.Contains(LayoutModes(), string(DefaultLayoutMode)) {
		t.Errorf("DefaultLayoutMode %q is not a listed layout", DefaultLayoutMode)
	}
	if !slices.Contains(BadgeModes(), string(DefaultBadgeMode)) {
		t.Errorf("DefaultBadgeMode %q is not a listed badge mode", DefaultBadgeMode)
	}
	if !slices.Contains(MotionModes(), string(DefaultMotionMode)) {
		t.Errorf("DefaultMotionMode %q is not a listed motion mode", DefaultMotionMode)
	}
}
