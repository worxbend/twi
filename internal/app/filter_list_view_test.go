package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/termtext"
)

// pickerPinWidth is wide enough that no pinned row is truncated.
const pickerPinWidth = 48

// pickerLinesPin is one pinned picker frame: the rows a picker draws for a
// state, at pickerPinWidth and the given height.
type pickerLinesPin struct {
	name   string
	height int
	setup  func(h *shellHarness)
	want   []string
}

// pickerPinHarness is a shell with animation off and one open channel, so a
// pin sees the picker's own rows and not a reveal frame.
func pickerPinHarness(t *testing.T) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.Chat.DefaultChannels = []string{"alpha"}
	h := newMockHarness(t, "alpha", cfg, nil)
	h.resize(96, 24)
	return h
}

// assertPickerLines checks every row is exactly pickerPinWidth cells, then
// compares the rows with trailing blanks trimmed against want.
func assertPickerLines(t *testing.T, lines, want []string) {
	t.Helper()
	got := make([]string, len(lines))
	for index, line := range lines {
		if width := termtext.Width(ansi.Strip(line)); width != pickerPinWidth {
			t.Errorf("row %d is %d cells wide, want %d: %q", index, width, pickerPinWidth, line)
		}
		got[index] = strings.TrimRight(ansi.Strip(line), " ")
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") || len(got) != len(want) {
		t.Fatalf("rows (-want +got):\n-%s\n+%s", strings.Join(want, "\n-"), strings.Join(got, "\n+"))
	}
}

func runPickerPins(t *testing.T, pins []pickerLinesPin, lines func(m shellModel, width, height int) []string) {
	t.Helper()
	for _, pin := range pins {
		t.Run(pin.name, func(t *testing.T) {
			h := pickerPinHarness(t)
			if pin.setup != nil {
				pin.setup(h)
			}
			assertPickerLines(t, lines(h.m, pickerPinWidth, pin.height), pin.want)
		})
	}
}

func TestPickerSelectedLineMirrorsTheDrawnWindow(t *testing.T) {
	// No results, or a pane too short for a list under its header, has no
	// highlighted row at all.
	if got := pickerSelectedLine(0, 0, 6); got != -1 {
		t.Fatalf("pickerSelectedLine with no rows = %d, want -1", got)
	}
	if got := pickerSelectedLine(0, 5, 1); got != -1 {
		t.Fatalf("pickerSelectedLine with a header-only pane = %d, want -1", got)
	}
	// With everything visible the highlight is one row past the header.
	if got := pickerSelectedLine(2, 5, 6); got != 3 {
		t.Fatalf("pickerSelectedLine(2, 5, 6) = %d, want 3", got)
	}
	// A scrolled window keeps the highlighted row inside it.
	got := pickerSelectedLine(9, 20, 6)
	if got < 1 || got > 5 {
		t.Fatalf("pickerSelectedLine(9, 20, 6) = %d, want a row inside the 5-line window", got)
	}
}

// pickerRowLines adapts a picker's row builder to the plain lines a pin reads.
func pickerRowLines(rows func(m shellModel, width, height int) filterListRows) func(m shellModel, width, height int) []string {
	return func(m shellModel, width, height int) []string {
		return rows(m, width, height).lines
	}
}

func TestCommandPaletteLinesPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the header alone", height: 1, want: []string{" Command"}},
		{
			name:   "empty list",
			height: 4,
			setup:  func(h *shellHarness) { h.m.overlays.palette.query = "zz-no-such" },
			want:   []string{" Command: zz-no-such", "  no matches", "", ""},
		},
		{
			name:   "scrolled selection",
			height: 5,
			setup:  func(h *shellHarness) { h.m.overlays.palette.selected = 10 },
			want: []string{
				" Command",
				"  Toggle activity column  space a",
				"  Widen chat  <",
				"> Narrow chat  >",
				"  Reset pane sizes  =",
			},
		},
		{
			// FEAT-004: a highlight the rows no longer reach is drawn on the
			// last row, the one enter and a click act on. It used to be drawn
			// on the first row while enter ran the last.
			name:   "out-of-range selection draws the last row",
			height: 3,
			setup: func(h *shellHarness) {
				h.m.overlays.palette.query = "channel"
				h.m.overlays.palette.selected = 99
			},
			want: []string{" Command: channel", "  Previous channel  [", "> Switch to #alpha  active"},
		},
	}, pickerRowLines(shellModel.commandPaletteRows))
}

func TestEmotePickerLinesPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the header alone", height: 1, want: []string{" Emote search"}},
		{
			name:   "empty list",
			height: 3,
			setup:  func(h *shellHarness) { h.m.overlays.emotePicker.query = "zz-no-such" },
			want:   []string{" Emote search: zz-no-such", "  no matches", ""},
		},
		{
			name:   "scrolled selection",
			height: 5,
			setup:  func(h *shellHarness) { h.m.overlays.emotePicker.selected = 6 },
			want:   []string{" Emote search", "  😂", "  🎉", "> 👀", "  🚀"},
		},
	}, pickerRowLines(shellModel.emotePickerRows))
}

func TestChannelPickerLinesPins(t *testing.T) {
	follows := []broadcast.FollowedChannel{
		{BroadcasterLogin: "gamma", BroadcasterName: "GammaTV"},
		{BroadcasterLogin: "delta", BroadcasterName: "Delta Streams"},
		{BroadcasterLogin: "epsilon", BroadcasterName: "epsilon"},
		{BroadcasterLogin: "zeta", BroadcasterName: "Zeta"},
		{BroadcasterLogin: "eta", BroadcasterName: "Eta"},
	}
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the header alone", height: 1, want: []string{" Open channel (enter=open, esc=cancel)"}},
		{
			name:   "no channel to offer",
			height: 3,
			setup: func(h *shellHarness) {
				cfg := config.Default()
				cfg.UI.AnimationMode = "off"
				cfg.Chat.DefaultChannels = nil
				h.m = newMockModel("", cfg)
			},
			want: []string{" Open channel (enter=open, esc=cancel)", "  no open or followed channels - type a name", ""},
		},
		{
			name:   "scrolled selection",
			height: 4,
			setup: func(h *shellHarness) {
				h.m.followedChannels.Channels = follows
				h.m.overlays.channelPicker.selected = 4
			},
			want: []string{
				" Open channel (enter=open, esc=cancel)",
				"  #epsilon · followed",
				"> #zeta · followed",
				"  #eta · followed",
			},
		},
		{
			// T-215: a partial follow list says so in the muted status row,
			// which takes one row from the list.
			name:   "partial follow list",
			height: 4,
			setup: func(h *shellHarness) {
				h.m.followedChannels = broadcast.FollowedChannelList{Channels: follows[:2], Partial: true}
			},
			want: []string{
				" Open channel (enter=open, esc=cancel)",
				"  showing first 2 followed channels",
				"> #alpha · open",
				"  #gamma (GammaTV) · followed",
			},
		},
	}, pickerRowLines(shellModel.channelPickerRows))
}

func TestCategoryPickerLinesPins(t *testing.T) {
	results := []broadcast.Game{
		{ID: "1", Name: "Art"}, {ID: "2", Name: "Chess"}, {ID: "3", Name: "Music"},
		{ID: "4", Name: "Retro"}, {ID: "5", Name: "Science & Technology"},
	}
	available := func(h *shellHarness) { useBroadcast(&h.m, "", broadcast.Ports{Games: &appFakeGameLookup{}}) }
	withResults := func(h *shellHarness) {
		available(h)
		h.m.overlays.categoryPicker.query = "e"
		h.m.overlays.categoryPicker.results = results
	}
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{
			name:   "height 1 is the header alone",
			height: 1,
			want:   []string{" Category search (enter=select, esc=cancel)"},
		},
		{
			name:   "scrolled selection",
			height: 4,
			setup: func(h *shellHarness) {
				withResults(h)
				h.m.overlays.categoryPicker.selected = 4
			},
			want: []string{
				" Category search: e",
				"  Music",
				"> Retro",
				"  Science & Technology",
			},
		},
	}, pickerRowLines(shellModel.categoryPickerRows))
}

// TestChannelPickerStatusRowPins covers FEAT-005: loading and a failed
// follow-list fetch used to replace the header, hiding the typed query.
func TestChannelPickerStatusRowPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{
			name:   "loading status sits under the header",
			height: 3,
			setup:  func(h *shellHarness) { h.m.overlays.channelPicker.loading = true },
			want:   []string{" Open channel (enter=open, esc=cancel)", "  loading follows...", "> #alpha · open"},
		},
		{
			name:   "the query survives loading",
			height: 3,
			setup: func(h *shellHarness) {
				h.m.overlays.channelPicker.loading = true
				h.m.overlays.channelPicker.query = "gam"
			},
			want: []string{" Open channel: gam", "  loading follows...", "> #gam · open by name"},
		},
		{
			name:   "the query survives an error",
			height: 3,
			setup: func(h *shellHarness) {
				h.m.overlays.channelPicker.err = "follow list unavailable"
				h.m.overlays.channelPicker.query = "al"
			},
			want: []string{" Open channel: al", "  follow list unavailable", "> #alpha · open"},
		},
		{
			name:   "a status row leaves no room at height 2",
			height: 2,
			setup:  func(h *shellHarness) { h.m.overlays.channelPicker.loading = true },
			want:   []string{" Open channel (enter=open, esc=cancel)", "  loading follows..."},
		},
	}, pickerRowLines(shellModel.channelPickerRows))
}

// TestCategoryPickerStatusRowPins covers FEAT-005: missing credentials, a
// search in flight and a failed search used to replace the header, hiding
// the typed query.
func TestCategoryPickerStatusRowPins(t *testing.T) {
	available := func(h *shellHarness) { useBroadcast(&h.m, "", broadcast.Ports{Games: &appFakeGameLookup{}}) }
	runPickerPins(t, []pickerLinesPin{
		{
			name:   "unavailable status sits under the header",
			height: 3,
			want: []string{
				" Category search (enter=select, esc=cancel)",
				"  unavailable (missing Twitch API credentials)",
				"> (no category)",
			},
		},
		{
			name:   "an empty query shows a hint",
			height: 3,
			setup:  available,
			want:   []string{" Category search (enter=select, esc=cancel)", "  type to search Twitch categories", "> (no category)"},
		},
		{
			name:   "the query survives a search",
			height: 3,
			setup: func(h *shellHarness) {
				available(h)
				h.m.overlays.categoryPicker.query = "che"
				h.m.overlays.categoryPicker.loading = true
			},
			want: []string{" Category search: che", "  searching...", "> (no category)"},
		},
		{
			name:   "the query survives an error",
			height: 3,
			setup: func(h *shellHarness) {
				available(h)
				h.m.overlays.categoryPicker.query = "che"
				h.m.overlays.categoryPicker.err = "Twitch rejected the request"
			},
			want: []string{" Category search: che", "  Twitch rejected the request", "> (no category)"},
		},
	}, pickerRowLines(shellModel.categoryPickerRows))
}

func TestThemeSettingsLinesPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the header alone", height: 1, want: []string{"Select a theme — the preview applies live"}},
	}, func(m shellModel, width, height int) []string {
		return m.themeSettingsLines(width, height, m.theme.Background)
	})
}

// TestThemeSettingsLinesScrolledSelection pins the theme page's window: the
// selection sits mid-window behind the chevron, between its neighbours, with
// the header above and the key hints below.
func TestThemeSettingsLinesScrolledSelection(t *testing.T) {
	h := pickerPinHarness(t)
	names := themeSettingsNames()
	selected := len(names) / 2
	h.m.overlays.themeSettings.selected = selected

	lines := h.m.themeSettingsLines(pickerPinWidth, 5, h.m.theme.Background)
	wantPrefixes := []string{
		"Select a theme",
		"  " + names[selected-1] + " ",
		"❯ " + names[selected] + " ",
		"  " + names[selected+1] + " ",
		"↑/↓ move",
	}
	if len(lines) != len(wantPrefixes) {
		t.Fatalf("theme page has %d rows, want %d", len(lines), len(wantPrefixes))
	}
	for index, prefix := range wantPrefixes {
		if row := ansi.Strip(lines[index]); !strings.HasPrefix(row, prefix) {
			t.Errorf("row %d = %q, want prefix %q", index, row, prefix)
		}
	}
}

// TestPickerEmptyRowIsQuiet pins the styling of the "no matches" row in the
// drawn palette: muted italic, unlike a result row.
func TestPickerEmptyRowIsQuiet(t *testing.T) {
	h := pickerPinHarness(t)
	h.m.overlays.active = overlayPalette
	h.m.overlays.palette.query = "zz-no-such"
	layout := h.m.layout()
	width := clampMin(layout.width-4, 1)
	tokens := h.m.tokens()
	want := renderRuns(width, tokens.Surface, run{text: termtext.Fit("  no matches", width), foreground: tokens.Muted, italic: true})
	if view := h.m.commandPaletteView(layout); !strings.Contains(view, want) {
		t.Fatalf("palette view lacks the muted italic empty row %q:\n%q", want, view)
	}
}

// TestPickerStatusRowIsQuiet pins FEAT-005's styling: a status row under the
// header is muted italic like the empty row, so it reads as a note about the
// list rather than an entry in it.
func TestPickerStatusRowIsQuiet(t *testing.T) {
	h := pickerPinHarness(t)
	h.m.overlays.active = overlayChannels
	h.m.overlays.channelPicker.loading = true
	layout := h.m.layout()
	width := clampMin(layout.width-4, 1)
	tokens := h.m.tokens()
	want := renderRuns(width, tokens.Surface, run{text: termtext.Fit("  loading follows...", width), foreground: tokens.Muted, italic: true})
	if view := h.m.channelPickerView(layout); !strings.Contains(view, want) {
		t.Fatalf("channel picker view lacks the muted italic status row %q:\n%q", want, view)
	}
}
