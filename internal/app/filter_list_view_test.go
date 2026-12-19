package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/chrome"
	"github.com/worxbend/twi/internal/app/widget"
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
	if got := chrome.PickerSelectedLine(0, 0, 6); got != -1 {
		t.Fatalf("pickerSelectedLine with no rows = %d, want -1", got)
	}
	if got := chrome.PickerSelectedLine(0, 5, 1); got != -1 {
		t.Fatalf("pickerSelectedLine with a header-only pane = %d, want -1", got)
	}
	// With everything visible the highlight is one row past the header.
	if got := chrome.PickerSelectedLine(2, 5, 6); got != 3 {
		t.Fatalf("pickerSelectedLine(2, 5, 6) = %d, want 3", got)
	}
	// A scrolled window keeps the highlighted row inside it.
	got := chrome.PickerSelectedLine(9, 20, 6)
	if got < 1 || got > 5 {
		t.Fatalf("pickerSelectedLine(9, 20, 6) = %d, want a row inside the 5-line window", got)
	}
}

// pickerRowLines adapts a picker's row builder to the plain lines a pin reads.
func pickerRowLines(rows func(m shellModel, width, height int) chrome.FilterListRows) func(m shellModel, width, height int) []string {
	return func(m shellModel, width, height int) []string {
		return rows(m, width, height).Lines
	}
}

// paletteCountRow is a pinned prompt row: the prompt and query on the left,
// the count flush right at pickerPinWidth.
func paletteCountRow(query, count string) string {
	left := chrome.FilterListPrompt + query
	return left + strings.Repeat(" ", pickerPinWidth-termtext.Width(left)-termtext.Width(count)) + count
}

func TestCommandPaletteLinesPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the prompt alone", height: 1, want: []string{paletteCountRow("search commands", "35 commands")}},
		{
			name:   "empty list",
			height: 4,
			setup:  func(h *shellHarness) { h.m.overlays.palette.Query = "zz-no-such" },
			want:   []string{paletteCountRow("zz-no-such", "0 commands"), "  no matches", "", ""},
		},
		{
			name:   "scrolled selection",
			height: 5,
			setup:  func(h *shellHarness) { h.m.overlays.palette.Selected = 10 },
			want: []string{
				paletteCountRow("search commands", "35 commands"),
				"  Open channel                          space c",
				"  Close current channel                 space x",
				"> Toggle channel sidebar                space e",
				"  Toggle activity column                space a",
			},
		},
		{
			// FEAT-004: a highlight the rows no longer reach is drawn on the
			// last row, the one enter and a click act on. It used to be drawn
			// on the first row while enter ran the last.
			name:   "out-of-range selection draws the last row",
			height: 3,
			setup: func(h *shellHarness) {
				h.m.overlays.palette.Query = "channel"
				h.m.overlays.palette.Selected = 99
			},
			want: []string{paletteCountRow("channel", "6 commands"), "  Previous channel                            [", "> Switch to #alpha                        active"},
		},
	}, pickerRowLines(commandPaletteRows))
}

func TestEmotePickerLinesPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the prompt alone", height: 1, want: []string{paletteCountRow("search emotes", "28 emotes")}},
		{
			name:   "empty list",
			height: 3,
			setup:  func(h *shellHarness) { h.m.overlays.emotePicker.Query = "zz-no-such" },
			want:   []string{paletteCountRow("zz-no-such", "0 emotes"), "  no matches", ""},
		},
		{
			// The built-in emoji are badged as such, flush right.
			name:   "scrolled selection",
			height: 5,
			setup:  func(h *shellHarness) { h.m.overlays.emotePicker.Selected = 6 },
			want: []string{
				paletteCountRow("search emotes", "28 emotes"),
				"  😂                                       emoji",
				"  🎉                                       emoji",
				"> 👀                                       emoji",
				"  🚀                                       emoji",
			},
		},
	}, pickerRowLines(emotePickerRows))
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
		{name: "height 1 is the prompt alone", height: 1, want: []string{paletteCountRow("channel name", "1 channel")}},
		{
			name:   "no channel to offer",
			height: 3,
			setup: func(h *shellHarness) {
				cfg := config.Default()
				cfg.UI.AnimationMode = "off"
				cfg.Chat.DefaultChannels = nil
				h.m = newMockModel("", cfg)
			},
			want: []string{paletteCountRow("channel name", "0 channels"), "  no open or followed channels - type a name", ""},
		},
		{
			name:   "scrolled selection",
			height: 4,
			setup: func(h *shellHarness) {
				h.m.followedChannels.Channels = follows
				h.m.overlays.channelPicker.Selected = 4
			},
			want: []string{
				paletteCountRow("channel name", "6 channels"),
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
				paletteCountRow("channel name", "3 channels"),
				"  showing first 2 followed channels",
				"> #alpha · open",
				"  #gamma (GammaTV) · followed",
			},
		},
	}, pickerRowLines(channelPickerRows))
}

func TestCategoryPickerLinesPins(t *testing.T) {
	results := []broadcast.Game{
		{ID: "1", Name: "Art"}, {ID: "2", Name: "Chess"}, {ID: "3", Name: "Music"},
		{ID: "4", Name: "Retro"}, {ID: "5", Name: "Science & Technology"},
	}
	available := func(h *shellHarness) { useBroadcast(&h.m, "", broadcast.Ports{Games: &appFakeGameLookup{}}) }
	withResults := func(h *shellHarness) {
		available(h)
		h.m.overlays.categoryPicker.Query = "e"
		h.m.overlays.categoryPicker.results = results
	}
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{
			name:   "height 1 is the bare prompt alone",
			height: 1,
			want:   []string{" ❯"},
		},
		{
			name:   "scrolled selection",
			height: 4,
			setup: func(h *shellHarness) {
				withResults(h)
				h.m.overlays.categoryPicker.Selected = 4
			},
			want: []string{
				paletteCountRow("e", "5 categories"),
				"  Science & Technology",
				"> Art",
				"  Music",
			},
		},
	}, pickerRowLines(categoryPickerRows))
}

// TestChannelPickerStatusRowPins covers FEAT-005: loading and a failed
// follow-list fetch used to replace the header, hiding the typed query.
func TestChannelPickerStatusRowPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{
			name:   "loading status sits under the header",
			height: 3,
			setup:  func(h *shellHarness) { h.m.overlays.channelPicker.loading = true },
			want:   []string{paletteCountRow("channel name", "1 channel"), "  loading follows...", "> #alpha · open"},
		},
		{
			name:   "the query survives loading",
			height: 3,
			setup: func(h *shellHarness) {
				h.m.overlays.channelPicker.loading = true
				h.m.overlays.channelPicker.Query = "gam"
			},
			want: []string{paletteCountRow("gam", "1 channel"), "  loading follows...", "> #gam · open by name"},
		},
		{
			name:   "the query survives an error",
			height: 3,
			setup: func(h *shellHarness) {
				h.m.overlays.channelPicker.err = "follow list unavailable"
				h.m.overlays.channelPicker.Query = "al"
			},
			want: []string{paletteCountRow("al", "2 channels"), "  follow list unavailable", "> #alpha · open"},
		},
		{
			name:   "a status row leaves no room at height 2",
			height: 2,
			setup:  func(h *shellHarness) { h.m.overlays.channelPicker.loading = true },
			want:   []string{paletteCountRow("channel name", "1 channel"), "  loading follows..."},
		},
	}, pickerRowLines(channelPickerRows))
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
				" ❯",
				"  unavailable (missing Twitch API credentials)",
				"> (no category)",
			},
		},
		{
			name:   "an empty query shows a hint",
			height: 3,
			setup:  available,
			want:   []string{" ❯", "  type to search Twitch categories", "> (no category)"},
		},
		{
			name:   "the query survives a search",
			height: 3,
			setup: func(h *shellHarness) {
				available(h)
				h.m.overlays.categoryPicker.Query = "che"
				h.m.overlays.categoryPicker.loading = true
			},
			want: []string{paletteCountRow("che", "0 categories"), "  searching...", "> (no category)"},
		},
		{
			name:   "the query survives an error",
			height: 3,
			setup: func(h *shellHarness) {
				available(h)
				h.m.overlays.categoryPicker.Query = "che"
				h.m.overlays.categoryPicker.err = "Twitch rejected the request"
			},
			want: []string{paletteCountRow("che", "0 categories"), "  Twitch rejected the request", "> (no category)"},
		},
	}, pickerRowLines(categoryPickerRows))
}

func TestThemeSettingsLinesPins(t *testing.T) {
	runPickerPins(t, []pickerLinesPin{
		{name: "no room", height: 0, want: []string{}},
		{name: "height 1 is the header alone", height: 1, want: []string{"Select a theme — the preview applies live   1/58"}},
	}, func(m shellModel, width, height int) []string {
		return themeSettingsLines(m, width, height, m.theme.Background)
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

	lines := themeSettingsLines(h.m, pickerPinWidth, 5, h.m.theme.Background)
	wantPrefixes := []string{
		"Select a theme",
		"  " + names[selected-1] + " ",
		"❯ " + names[selected] + " ",
		"  " + names[selected+1] + " ",
		"  ↑/↓ move  enter save  esc cancel",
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
	h.press(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
	h.typeText("zz-no-such")
	layout := harnessLayout(h)
	width := max(layout.width-4, 1)
	tokens := tokens(h.m)
	want := widget.RenderRuns(width, tokens.Surface, widget.Run{Text: termtext.Fit("  no matches", width), Foreground: tokens.Muted, Italic: true})
	if view := commandPaletteView(h.m, layout); !strings.Contains(view, want) {
		t.Fatalf("palette view lacks the muted italic empty row %q:\n%q", want, view)
	}
}

// TestPickerStatusRowIsQuiet pins FEAT-005's styling: a status row under the
// header is muted italic like the empty row, so it reads as a note about the
// list rather than an entry in it.
func TestPickerStatusRowIsQuiet(t *testing.T) {
	h := pickerPinHarness(t)
	leaderPress(h, leaderChannelPickerRune)
	h.m.overlays.channelPicker.loading = true
	layout := harnessLayout(h)
	width := max(layout.width-4, 1)
	tokens := tokens(h.m)
	want := widget.RenderRuns(width, tokens.Surface, widget.Run{Text: termtext.Fit("  loading follows...", width), Foreground: tokens.Muted, Italic: true})
	if view := channelPickerView(h.m, layout); !strings.Contains(view, want) {
		t.Fatalf("channel picker view lacks the muted italic status row %q:\n%q", want, view)
	}
}
