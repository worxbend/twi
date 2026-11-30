package render

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
	"github.com/worxbend/twi/internal/twitch"
)

func TestFragmentWithDefaultBackgroundFillsOnlyWhenUnset(t *testing.T) {
	withoutBackground := Fragment{Kind: FragmentText, Text: "hi", Style: FragmentStyle{Foreground: "#ffffff"}}
	filled := fragmentWithDefaultBackground(withoutBackground, "#111018")
	if filled.Style.Background != "#111018" {
		t.Fatalf("Background = %q, want #111018", filled.Style.Background)
	}
	if withoutBackground.Style.Background != "" {
		t.Fatal("fragmentWithDefaultBackground mutated the original fragment")
	}

	withBackground := Fragment{Kind: FragmentText, Text: "hi", Style: FragmentStyle{Background: "#9146ff"}}
	unchanged := fragmentWithDefaultBackground(withBackground, "#111018")
	if unchanged.Style.Background != "#9146ff" {
		t.Fatalf("Background = %q, want existing #9146ff preserved", unchanged.Style.Background)
	}
}

// backgroundOnlySGRCode renders a single Background-only fragment to learn
// exactly which SGR code this test environment's detected color profile
// (truecolor, 256-color, or ANSI16) produces for hex, so assertions below
// don't hardcode a specific profile's downsampled color code.
func backgroundOnlySGRCode(t *testing.T, hex string) string {
	t.Helper()
	ref := Row{Fragments: []Fragment{{Kind: FragmentText, Text: "x", Style: FragmentStyle{Background: hex}}}}
	out := ref.TerminalString()
	start := strings.Index(out, "\x1b[")
	end := strings.Index(out, "m")
	if start < 0 || end < 0 || end <= start+2 {
		t.Fatalf("could not parse an SGR sequence out of %q", out)
	}
	return out[start+2 : end]
}

func TestTerminalStringWithBackgroundAppliesPastEmbeddedResets(t *testing.T) {
	background := "#111018"
	backgroundCode := backgroundOnlySGRCode(t, background)

	row := Row{Fragments: []Fragment{
		{Kind: FragmentText, Text: "red", Style: FragmentStyle{Foreground: "#ff0000"}},
		{Kind: FragmentText, Text: " plain"},
		{Kind: FragmentUsername, Text: "green", Style: FragmentStyle{Foreground: "#00ff00"}},
	}}

	// Plain TerminalString leaves every fragment's background empty, so
	// each fragment's own SGR reset ends any background coloring — this is
	// the exact bug: only text before the *first* reset would ever show a
	// background if the whole row were later wrapped in an outer style.
	plain := row.TerminalString()
	if strings.Contains(plain, backgroundCode+"m") {
		t.Fatalf("TerminalString() unexpectedly contains the background SGR code %q: %q", backgroundCode, plain)
	}

	// TerminalStringWithBackground must apply the background to every
	// fragment independently, so it survives each fragment's own reset.
	withBg := row.TerminalStringWithBackground(background)
	backgroundCount := strings.Count(withBg, backgroundCode+"m")
	if backgroundCount < 3 {
		t.Fatalf("TerminalStringWithBackground(%s) applied background %d times, want at least 3 (once per fragment):\n%q", background, backgroundCount, withBg)
	}
}

// TestOuterBackgroundStopsAtFirstInnerReset pins what an outer lipgloss
// Background does to two already-styled spans. Row.TerminalStringWithBackground
// exists because that wrap does not survive the first span's reset.
func TestOuterBackgroundStopsAtFirstInnerReset(t *testing.T) {
	const bg = "#111018"
	code := backgroundOnlySGRCode(t, bg)
	a := lipgloss.NewStyle().Foreground(lipgloss.Color("#ff0000")).Render("AAA")
	b := lipgloss.NewStyle().Foreground(lipgloss.Color("#00ff00")).Render("BBB")
	out := lipgloss.NewStyle().Background(lipgloss.Color(bg)).Render(a + b)

	bAt := strings.Index(out, "BBB")
	if bAt < 0 {
		t.Fatalf("second span missing from %q", out)
	}
	// The second span is drawn only after a reset, and the SGR that opens it
	// does not repeat the outer background.
	before := out[:bAt]
	reset := strings.LastIndex(before, "\x1b[m")
	if reset < 0 {
		t.Fatalf("no reset before the second span: %q", out)
	}
	if strings.Contains(before[reset:], code) {
		t.Fatalf("outer background %q reaches the second span: %q", code, out)
	}
}

// TestRowWidthMatchesPrintedWidthWithControls pins that ESC and RLO, which
// the terminal never prints, do not make Row.Width disagree with the cells
// the printed row occupies.
func TestRowWidthMatchesPrintedWidthWithControls(t *testing.T) {
	msg := twitch.ChatMessage{
		DisplayName: "alice",
		AuthorLogin: "alice",
		Type:        twitch.MessageTypeChat,
		Text:        "a\x1b[2Jb \u202eevil",
	}
	rows := Rows(msg, DefaultOptions(40))
	if len(rows) == 0 {
		t.Fatal("Rows returned no rows")
	}
	var plain string
	for _, row := range rows {
		plain += row.Plain()
		printed := uniseg.StringWidth(ansi.Strip(row.TerminalString()))
		if got := row.Width(); got != printed {
			t.Fatalf("Row.Width() = %d, printed width = %d\nplain: %q\nstyled: %q",
				got, printed, row.Plain(), row.TerminalString())
		}
	}
	if strings.ContainsAny(plain, "\x1b\u202e") {
		t.Fatalf("printed row kept ESC or RLO: %q", plain)
	}
	if !strings.Contains(plain, "a[2Jb") || !strings.Contains(plain, "evil") {
		t.Fatalf("printed row dropped the visible text: %q", plain)
	}
}

func TestTerminalStringWithBackgroundPreservesExplicitFragmentBackground(t *testing.T) {
	defaultCode := backgroundOnlySGRCode(t, "#111018")
	explicitCode := backgroundOnlySGRCode(t, "#9146ff")

	row := Row{Fragments: []Fragment{
		{Kind: FragmentText, Text: "AB", Style: FragmentStyle{Background: "#9146ff"}},
	}}
	out := row.TerminalStringWithBackground("#111018")
	if strings.Contains(out, defaultCode+"m") {
		t.Fatalf("TerminalStringWithBackground overrode an explicit fragment background: %q", out)
	}
	if !strings.Contains(out, explicitCode+"m") {
		t.Fatalf("TerminalStringWithBackground dropped the explicit fragment background: %q", out)
	}
}
