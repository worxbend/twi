package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestRenderRunsPreservesWidthAndText(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	line := renderRuns(24, tokens.Surface,
		run{Text: "one", Foreground: tokens.Accent, Bold: true},
		run{Text: " | ", Foreground: tokens.Faint},
		run{Text: "two 視聴", Foreground: tokens.Text},
	)
	if got := lipgloss.Width(line); got != 24 {
		t.Fatalf("renderRuns width = %d, want 24: %q", got, line)
	}
	if plain := ansi.Strip(line); plain != "one | two 視聴          " {
		t.Fatalf("renderRuns text = %q, want the runs joined and padded", plain)
	}
}

func TestRenderRunsTruncatesOverflow(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	line := renderRuns(5, tokens.Surface, run{Text: "abcdefgh", Foreground: tokens.Text})
	if got := lipgloss.Width(line); got != 5 {
		t.Fatalf("renderRuns overflow width = %d, want 5: %q", got, line)
	}
	if plain := ansi.Strip(line); plain != "abcde" {
		t.Fatalf("renderRuns overflow text = %q, want %q", plain, "abcde")
	}
}

// A blank theme color renders unstyled (theme.NormalizePalette). Painting it
// in the line background instead would hide the text.
func TestRenderRunsLeavesBlankForegroundUnstyled(t *testing.T) {
	line := renderRuns(3, "#112233", run{Text: "abc"})
	if strings.Contains(line, "38;") {
		t.Fatalf("renderRuns set a foreground for a blank run color: %q", line)
	}
	if plain := ansi.Strip(line); plain != "abc" {
		t.Fatalf("renderRuns text = %q, want %q", plain, "abc")
	}
}

func TestStyleLineSpansKeepsTextAndColorsOnlyTheSpan(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	plain := " *1:Chat  2:Info"
	line := styleLineSpans(plain, 20,
		run{Foreground: tokens.Muted, Background: tokens.Track},
		lineSpan{Start: 0, End: 8, Piece: run{Foreground: tokens.OnAccent, Background: tokens.Accent, Bold: true}},
	)
	if got := lipgloss.Width(line); got != 20 {
		t.Fatalf("styleLineSpans width = %d, want 20: %q", got, line)
	}
	if stripped := ansi.Strip(line); stripped != termtext.Fit(plain, 20) {
		t.Fatalf("styleLineSpans changed the text: %q, want %q", stripped, termtext.Fit(plain, 20))
	}
	// The label must survive as one contiguous styled chunk: substring
	// matching on styled output is how the tab bar tests (and terminal
	// search) find it.
	if !strings.Contains(line, "*1:Chat") {
		t.Fatalf("styleLineSpans broke the label into per-cell chunks: %q", line)
	}
}

func TestProgressBarWidthAndFillStates(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	for _, fraction := range []float64{0, 0.37, 0.5, 1} {
		bar := progressBar(model, 16, fraction, canvasBackground(model), 0)
		if got := lipgloss.Width(bar); got != 16 {
			t.Fatalf("progressBar(%v) width = %d, want 16: %q", fraction, got, bar)
		}
	}
	empty := progressBar(model, 16, 0, canvasBackground(model), 0)
	full := progressBar(model, 16, 1, canvasBackground(model), 0)
	if strings.Contains(empty, progressFullGlyph) {
		t.Fatalf("empty progress bar drew a fill cell: %q", empty)
	}
	if count := strings.Count(full, progressFullGlyph); count != 16 {
		t.Fatalf("full progress bar fill cells = %d, want 16: %q", count, full)
	}
}

func TestProgressBarAdvancesInSubCellSteps(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	// 1/32 of a 16-cell bar is half a cell: no full glyph, one partial.
	bar := progressBar(model, 16, 1.0/32, canvasBackground(model), 0)
	if strings.Contains(bar, progressFullGlyph) {
		t.Fatalf("sub-cell progress drew a full cell: %q", bar)
	}
	partial := false
	for _, glyph := range progressBarGlyphs {
		if strings.Contains(bar, glyph) {
			partial = true
			break
		}
	}
	if !partial {
		t.Fatalf("sub-cell progress drew no partial glyph: %q", bar)
	}
}

func TestStyledPickerLinesKeepTextContiguous(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	lines := []string{" Command: quit", "> Quit  q / ctrl+c", "  Focus composer  tab"}
	styled := stylePickerLines(tokens(model), filterListRows{Lines: lines, SelectedRow: 1, EmptyRow: -1}, 30)
	if len(styled) != len(lines) {
		t.Fatalf("stylePickerLines returned %d lines, want %d", len(styled), len(lines))
	}
	for index, line := range styled {
		if got := lipgloss.Width(line); got != 30 {
			t.Fatalf("styled line %d width = %d, want 30: %q", index, got, line)
		}
	}
	joined := strings.Join(styled, "\n")
	for _, want := range []string{"Command", "Quit", "Focus composer"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("styled picker lines lost %q:\n%s", want, joined)
		}
	}
}

func TestStatusLineSemanticStates(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 120, 24

	model.channels.ensure("alpha").stream.live = true
	model.channels.ensure("alpha").stream.since = time.Time{}
	live := statusLine(model, 120)
	if !strings.Contains(live, "LIVE") {
		t.Fatalf("live status line missing the LIVE badge:\n%s", live)
	}

	model.channels.ensure("alpha").stream.live = false
	offline := statusLine(model, 120)
	if !strings.Contains(offline, "OFFLINE") {
		t.Fatalf("offline status line missing the OFFLINE badge:\n%s", offline)
	}
	if live == offline {
		t.Fatal("live and offline status lines rendered identically; the badge state did not change")
	}
	if got := lipgloss.Width(offline); got != 120 {
		t.Fatalf("status line width = %d, want 120", got)
	}
}

func TestHelpViewStylesKeycapsWithoutChangingText(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.helpExpanded = true
	view := helpView(model, 100, 5)
	plain := ansi.Strip(view)
	for _, want := range []string{"ctrl+p", "?", "quit"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expanded help missing %q:\n%s", want, plain)
		}
	}
	for number, line := range strings.Split(view, "\n") {
		if got := lipgloss.Width(line); got != 100 {
			t.Fatalf("help line %d width = %d, want 100: %q", number+1, got, line)
		}
	}
}

// formRow is one unselected form row as styleFormLines draws it: the row
// text, fitted to the pane width, in a single foreground on Surface.
func formRow(tokens theme.Tokens, width int, text, foreground string, bold bool) string {
	return renderRuns(width, tokens.Surface, run{Text: termtext.Fit(text, width), Foreground: foreground, Bold: bold})
}

func TestStyleFormLinesIgnoresStatusWordsInUserValues(t *testing.T) {
	const width = 80
	tests := []struct {
		name  string
		lines func(m shellModel) []string
		row   int
		text  string
	}{
		{
			name: "stream title containing failed",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Channels: &appFakeChannelManager{}})
				loadStreamInfo(&m, broadcast.ChannelInfo{Title: "run failed"})
				selectStreamInfoField(&m, streamInfoFieldLanguage)
				return styleFormLines(tokens(m), streamInfoLines(m, width, 10), width)
			},
			row:  1,
			text: "  Title: run failed",
		},
		{
			name: "stream tags containing saved",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Channels: &appFakeChannelManager{}})
				loadStreamInfo(&m, broadcast.ChannelInfo{Tags: []string{"saved", "chill"}})
				selectStreamInfoField(&m, streamInfoFieldTitle)
				return styleFormLines(tokens(m), streamInfoLines(m, width, 10), width)
			},
			row:  4,
			text: "  Tags: saved, chill",
		},
		{
			name: "marker description containing failed",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Markers: &appFakeMarkerManager{}})
				m.markers.loaded = true
				m.markers.markers = []broadcast.StreamMarker{{PositionSeconds: 83, Description: "boss attempt failed"}, {Description: "win"}}
				m.markers.selected = 1
				return styleFormLines(tokens(m), streamMarkersLines(m, width, 10), width)
			},
			row:  1,
			text: "  1:23  boss attempt failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			tokens := tokens(h.m)
			lines := tt.lines(h.m)
			if want := formRow(tokens, width, tt.text, tokens.Text, false); lines[tt.row] != want {
				t.Fatalf("row %d = %q, want plain text styling %q", tt.row, lines[tt.row], want)
			}
		})
	}
}

func TestStyleFormLinesDrawsEveryWrappedErrorLineAsError(t *testing.T) {
	const width = 30
	const reason = "twitch rejected the request because the token lacks a scope"
	tests := []struct {
		name    string
		lines   func(m shellModel) []string
		first   int
		message string
	}{
		{
			name: "stream info load failure",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Channels: &appFakeChannelManager{}})
				onStreamInfoLoaded(&m, streamInfoLoadedMsg{err: errors.New(reason)})
				return styleFormLines(tokens(m), streamInfoLines(m, width, 12), width)
			},
			first:   1,
			message: "Load failed: " + reason,
		},
		{
			name: "stream info save failure",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Channels: &appFakeChannelManager{}})
				loadStreamInfo(&m, broadcast.ChannelInfo{})
				onStreamInfoSaved(&m, streamInfoSavedMsg{err: errors.New(reason)})
				return styleFormLines(tokens(m), streamInfoLines(m, width, 12), width)
			},
			first:   0,
			message: "Stream Info: save failed: " + reason,
		},
		{
			name: "marker create failure",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Markers: &appFakeMarkerManager{}})
				m.markers.loaded = true
				m.markers.createErr = reason
				return styleFormLines(tokens(m), streamMarkersLines(m, width, 12), width)
			},
			first:   1,
			message: "Create failed: " + reason,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			tokens := tokens(h.m)
			lines := tt.lines(h.m)
			wrapped := termtext.WrapIndented(tt.message, " ", width)
			if len(wrapped) < 2 {
				t.Fatalf("message wraps to %d line(s) at width %d, want a continuation line", len(wrapped), width)
			}
			for offset, text := range wrapped {
				row := tt.first + offset
				if want := formRow(tokens, width, text, tokens.ErrorText, false); lines[row] != want {
					t.Fatalf("row %d = %q, want error styling %q", row, lines[row], want)
				}
			}
		})
	}
}

func TestStyleFormLinesDrawsConfirmationsAsSuccess(t *testing.T) {
	const width = 80
	tests := []struct {
		name  string
		lines func(m shellModel) []string
		text  string
	}{
		{
			name: "stream info saved",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Channels: &appFakeChannelManager{}})
				loadStreamInfo(&m, broadcast.ChannelInfo{})
				onStreamInfoSaved(&m, streamInfoSavedMsg{})
				return styleFormLines(tokens(m), streamInfoLines(m, width, 10), width)
			},
			text: " Stream Info: saved",
		},
		{
			name: "marker created",
			lines: func(m shellModel) []string {
				useBroadcast(&m, "", broadcast.Ports{Markers: &appFakeMarkerManager{}})
				m.markers.loaded = true
				m.markers.createOK = true
				return styleFormLines(tokens(m), streamMarkersLines(m, width, 10), width)
			},
			text: streamMarkersPaneHeader + " (marker created!)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newMockHarness(t, "example", config.Default(), nil)
			tokens := tokens(h.m)
			if got, want := tt.lines(h.m)[0], formRow(tokens, width, tt.text, tokens.SuccessText, true); got != want {
				t.Fatalf("status row = %q, want success styling %q", got, want)
			}
		})
	}
}
