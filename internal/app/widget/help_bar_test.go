package widget

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestHelpLineRunsStyleKeysWithoutChangingText(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	line := "ctrl+p: commands | ⌨ quick | tab"
	want := []Run{
		keycap("ctrl+p", tokens),
		{Text: ": ", Foreground: tokens.Faint},
		{Text: "commands", Foreground: tokens.Muted},
		SeparatorRun(" | ", tokens),
		{Text: "⌨ ", Foreground: tokens.Accent, Bold: true},
		{Text: "quick", Foreground: tokens.Muted},
		SeparatorRun(" | ", tokens),
		{Text: "tab", Foreground: tokens.Muted},
	}
	got := helpLineRuns(line, tokens)
	if !slices.Equal(got, want) {
		t.Fatalf("helpLineRuns(%q) =\n%#v\nwant\n%#v", line, got, want)
	}
	var text strings.Builder
	for _, run := range got {
		text.WriteString(run.Text)
	}
	if text.String() != line {
		t.Fatalf("runs spell %q, want the line unchanged %q", text.String(), line)
	}
}

func TestRenderHelpBarLeadsWithGlyphOnlyWhenWide(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	lines := []string{" ^p | tab", " ?: help"}
	rows := strings.Split(RenderHelpBar(lines, 12, tokens), "\n")
	if len(rows) != len(lines) {
		t.Fatalf("RenderHelpBar drew %d rows, want %d", len(rows), len(lines))
	}
	if got := ansi.Strip(rows[0]); got != termtext.Fit("⌨ ^p | tab", 12) {
		t.Errorf("first row = %q, want the glyph-led line", got)
	}
	if got := ansi.Strip(rows[1]); got != termtext.Fit(" ?: help", 12) {
		t.Errorf("second row = %q, want it unchanged", got)
	}
	if lines[0] != " ^p | tab" {
		t.Errorf("RenderHelpBar changed its input to %q", lines[0])
	}
	if got := ansi.Strip(RenderHelpBar([]string{" ^p"}, 5, tokens)); got != termtext.Fit(" ^p", 5) {
		t.Errorf("narrow row = %q, want no glyph", got)
	}
}
