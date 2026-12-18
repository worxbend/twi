package widget

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// TestStyledTextMatchesLipgloss pins StyledText's direct SGR path to the
// bytes lipgloss.Style.Render writes for the same span, so a golden frame
// cannot tell which one drew it. Text with a tab, newline or carriage return
// takes the lipgloss path, and the table covers it too.
func TestStyledTextMatchesLipgloss(t *testing.T) {
	colors := []string{"", "#ff8800", "#0A0B0C", "#abc", "9", "200", "not-a-color"}
	texts := []string{"", " ", "    ", "chat", "視聴者", "😀", "👍🏽", "1️⃣", "\x1b[1mbold\x1b[m", "a\tb", "two\nlines", "cr\rhere", "crlf\r\nline"}
	for _, text := range texts {
		for _, foreground := range colors {
			for _, background := range colors {
				for _, bold := range []bool{false, true} {
					want := lipgloss.NewStyle().
						Foreground(lipgloss.Color(foreground)).
						Background(lipgloss.Color(background)).
						Bold(bold).
						Render(text)
					if got := StyledText(text, foreground, background, bold); got != want {
						t.Errorf("StyledText(%q, %q, %q, %v) = %q, want lipgloss's %q", text, foreground, background, bold, got, want)
					}
				}
			}
		}
	}
}

// TestBackgroundHelpersMatchLipgloss pins BackgroundSpaces and
// BackgroundStyledLine, which now draw through StyledText, to the
// background-only lipgloss style they used to render with.
func TestBackgroundHelpersMatchLipgloss(t *testing.T) {
	backgrounds := []string{"", "#1e1e2e", "#fff", "4", "bogus"}
	for _, background := range backgrounds {
		style := lipgloss.NewStyle().Background(lipgloss.Color(background))
		for _, count := range []int{1, 3, 80} {
			if got, want := BackgroundSpaces(count, background), style.Render(strings.Repeat(" ", count)); got != want {
				t.Errorf("BackgroundSpaces(%d, %q) = %q, want %q", count, background, got, want)
			}
		}
		if background == "" {
			continue // BackgroundStyledLine leaves text bare without a background.
		}
		for _, text := range []string{"too narrow", "視聴者 😀", "a\tb", "x\ny"} {
			if got, want := BackgroundStyledLine(text, background), style.Render(text); got != want {
				t.Errorf("BackgroundStyledLine(%q, %q) = %q, want %q", text, background, got, want)
			}
		}
	}
	for _, count := range []int{0, -1} {
		if got := BackgroundSpaces(count, "#000000"); got != "" {
			t.Errorf("BackgroundSpaces(%d, ...) = %q, want empty", count, got)
		}
	}
}
