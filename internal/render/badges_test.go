package render

import (
	"testing"

	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// badgeStyles is the single source for three different views of a badge: the
// glyph, the theme color, and the compact text label. This test walks the
// table and checks each view reports what the table says, so a badge set added
// with a missing field cannot render half-styled.
//
// It also enforces the width-1 glyph invariant. A width-2 glyph (any
// emoji-presentation codepoint) would silently push message text out of
// alignment on every row that carries that badge.
func TestBadgeStylesStayInSync(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	for setID, style := range badgeStyles {
		if style.glyph == "" {
			t.Errorf("badge %q has no glyph", setID)
		} else if got := termtext.Width(style.glyph); got != 1 {
			t.Errorf("badge %q glyph %q width = %d cells, want 1", setID, style.glyph, got)
		}

		glyph, ok := BadgeGlyph(setID)
		if !ok || glyph != style.glyph {
			t.Errorf("BadgeGlyph(%q) = %q, %t; want %q, true", setID, glyph, ok, style.glyph)
		}
		if got, want := badgeGlyphColor(setID, tokens), tokens.Color(style.kind); got != want {
			t.Errorf("badgeGlyphColor(%q) = %q, want %q", setID, got, want)
		}

		// An empty shortLabel is deliberate for sets with no accepted
		// abbreviation ("staff", "turbo"): they keep their raw set ID.
		wantLabel := "[" + setID + "]"
		if style.shortLabel != "" {
			wantLabel = "[" + style.shortLabel + "]"
		}
		if got := compactBadgeLabel(twitch.Badge{SetID: setID}); got != wantLabel {
			t.Errorf("compactBadgeLabel(%q) = %q, want %q", setID, got, wantLabel)
		}
	}
}

// An unknown badge set has to degrade in all three views at once: a neutral
// single-cell marker, the muted color, and its raw set ID as the label.
func TestUnknownBadgeSetFallsBack(t *testing.T) {
	const setID = "not-a-real-badge-set"
	tokens := theme.For(theme.DefaultPalette())

	fallback, ok := BadgeGlyph(setID)
	if ok {
		t.Errorf("BadgeGlyph reported an unknown set as known: %q", fallback)
	}
	if termtext.Width(fallback) != 1 {
		t.Errorf("unknown-badge fallback %q width = %d cells, want 1", fallback, termtext.Width(fallback))
	}
	if got := badgeGlyphColor(setID, tokens); got != tokens.Muted {
		t.Errorf("badgeGlyphColor(%q) = %q, want the muted color %q", setID, got, tokens.Muted)
	}
	if got, want := compactBadgeLabel(twitch.Badge{SetID: setID}), "["+setID+"]"; got != want {
		t.Errorf("compactBadgeLabel(%q) = %q, want %q", setID, got, want)
	}
	if got, want := compactBadgeLabel(twitch.Badge{}), "[badge]"; got != want {
		t.Errorf("compactBadgeLabel of an empty set ID = %q, want %q", got, want)
	}
}

func TestBadgeGlyphLookupIsCaseInsensitive(t *testing.T) {
	glyph, ok := BadgeGlyph("  MODERATOR ")
	if !ok {
		t.Fatal("BadgeGlyph did not match a padded, upper-case badge set")
	}
	if want, _ := BadgeGlyph("moderator"); glyph != want {
		t.Fatalf("BadgeGlyph case mismatch: got %q, want %q", glyph, want)
	}
}

// TestBadgeLabelsAppendVersion pins the version suffix rule both label
// builders share: a version other than "1" is appended, and the compact label
// appends it only to a name of at most three cells.
func TestBadgeLabelsAppendVersion(t *testing.T) {
	tests := []struct {
		name        string
		badge       twitch.Badge
		wantLabel   string
		wantCompact string
	}{
		{"version appended", twitch.Badge{SetID: "subscriber", ID: "12"}, "[subscriber/12]", "[sub/12]"},
		{"version one omitted", twitch.Badge{SetID: "moderator", ID: "1"}, "[moderator]", "[mod]"},
		{"no version", twitch.Badge{SetID: "vip"}, "[vip]", "[vip]"},
		{"compact name too wide", twitch.Badge{SetID: "founder", ID: "0"}, "[founder/0]", "[found]"},
		{"unknown short set", twitch.Badge{SetID: "abc", ID: "2"}, "[abc/2]", "[abc/2]"},
		{"empty set ID", twitch.Badge{ID: "3"}, "[badge/3]", "[badge]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := badgeLabel(tt.badge); got != tt.wantLabel {
				t.Errorf("badgeLabel = %q, want %q", got, tt.wantLabel)
			}
			if got := compactBadgeLabel(tt.badge); got != tt.wantCompact {
				t.Errorf("compactBadgeLabel = %q, want %q", got, tt.wantCompact)
			}
		})
	}
}
