package chrome

import (
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestThemePickerListHeightDropsChromeOnShortPages(t *testing.T) {
	for height, want := range map[int]int{0: 0, 1: 0, 2: 1, 3: 2, 4: 2, 6: 4, 7: 4, 12: 9} {
		if got := ThemePickerListHeight(height); got != want {
			t.Errorf("ThemePickerListHeight(%d) = %d, want %d", height, got, want)
		}
	}
}

// livePicker is a theme page drawn in the live palette, highlighting
// selected among every selectable theme.
func livePicker(live, selected string) ThemePicker {
	palette := theme.Resolve(live, theme.Palette{})
	names := theme.Names()
	return ThemePicker{
		Names:      names,
		Selected:   slices.Index(names, selected),
		ActiveName: live,
		Palette:    palette,
		Tokens:     theme.For(palette),
	}
}

func TestThemePageLinesFillTheNarrowPageAndMarkTheActiveTheme(t *testing.T) {
	palette := theme.DefaultPalette()
	picker := ThemePicker{
		Names:      []string{"alpha", "beta", "custom"},
		Selected:   7, // out of range: drawn clamped onto the last entry
		ActiveName: "beta",
		Palette:    palette,
		Tokens:     theme.For(palette),
	}
	const width, height = 60, 8
	lines := ThemePageLines(picker, width, height, palette.Background)
	wantPrefixes := []string{"Select a theme — the preview applies live", "", "  alpha ", "  beta (active)", "❯ custom", "", "", "  ↑/↓ move  home/end jump  enter save  esc cancel"}
	if len(lines) != height {
		t.Fatalf("ThemePageLines drew %d rows, want %d", len(lines), height)
	}
	for i, prefix := range wantPrefixes {
		row := ansi.Strip(lines[i])
		if termtext.Width(row) != width || !strings.HasPrefix(row, prefix) {
			t.Errorf("row %d = %q, want %d cells starting %q", i, row, width, prefix)
		}
	}
	// The header ends in the list position, the selection clamped.
	if row := ansi.Strip(lines[0]); !strings.HasSuffix(row, "  3/3") {
		t.Errorf("header = %q, want the position 3/3 flush right", row)
	}
	// The alpha and beta names are unknown, so their tone is blank; the
	// unset custom palette draws dotted swatches, not solid blocks.
	if row := ansi.Strip(lines[4]); !strings.Contains(row, themeSwatchEmptyCell) || strings.Contains(row, themeSwatchCell) {
		t.Errorf("custom row = %q, want empty swatch cells", row)
	}
	if got := ThemePageLines(picker, 0, height, palette.Background); got != nil {
		t.Errorf("ThemePageLines at width 0 = %q, want nil", got)
	}
}

func TestThemePageSplitsIntoListAndPreviewFromItsMinimumWidth(t *testing.T) {
	picker := livePicker("claude", "gruvbox")
	for _, tt := range []struct {
		width   int
		preview bool
	}{{themeSplitMinWidth - 1, false}, {themeSplitMinWidth, true}, {200, true}} {
		lines := ThemePageLines(picker, tt.width, 24, picker.Palette.Background)
		page := ansi.Strip(strings.Join(lines, "\n"))
		if got := strings.Contains(page, "Preview · gruvbox · dark"); got != tt.preview {
			t.Errorf("width %d: preview card drawn = %v, want %v:\n%s", tt.width, got, tt.preview, page)
		}
		header := ansi.Strip(lines[0])
		if want := strconv.Itoa(picker.Selected+1) + "/" + strconv.Itoa(len(picker.Names)); !strings.Contains(header, want) {
			t.Errorf("width %d: header %q lacks the position %q", tt.width, header, want)
		}
	}
}

func TestThemePageTagsEachEntryDarkOrLight(t *testing.T) {
	picker := livePicker("claude", "github-light")
	lines := ThemePageLines(picker, 120, 40, picker.Palette.Background)
	tones := map[string]string{"github-light": "light", "gruvbox": "dark", "gruvbox-light": "light", "dracula": "dark"}
	page := ansi.Strip(strings.Join(lines, "\n"))
	for name, tone := range tones {
		pattern := regexp.MustCompile(regexp.QuoteMeta(name) + ` +` + tone + `\b`)
		if !pattern.MatchString(page) {
			t.Errorf("entry %q is not tagged %q:\n%s", name, tone, page)
		}
	}
}

// sgrColor matches a truecolor foreground or background in an SGR sequence.
var sgrColor = regexp.MustCompile(`[34]8;2;(\d+);(\d+);(\d+)`)

// previewColors is every color the preview card of a palette may draw in:
// the palette's own, its derived tokens, the identity colors and card tints
// of the sample authors, the tab pill's text, and the page background.
func previewColors(t *testing.T, palette theme.Palette, background string) map[string]bool {
	t.Helper()
	tokens := theme.For(palette)
	colors := []string{background, theme.ContrastCorrectedForeground(palette.Background, palette.Accent, tokens.OnAccent)}
	colors = appendStringFields(colors, reflect.ValueOf(palette))
	colors = appendStringFields(colors, reflect.ValueOf(tokens))
	for index, message := range previewChat {
		author := theme.IdentityColor(message.login, []string{palette.Background, palette.Surface}, palette.Foreground)
		colors = append(colors, author, widget.CardTint(palette.Surface, author, index%2 == 1))
	}
	allowed := map[string]bool{}
	for _, color := range colors {
		if rgb, ok := sgrRGB(color); ok {
			allowed[rgb] = true
		}
	}
	return allowed
}

// appendStringFields appends every string field of a struct, those of its
// embedded structs included.
func appendStringFields(colors []string, value reflect.Value) []string {
	for _, field := range value.Fields() {
		switch field.Kind() {
		case reflect.String:
			colors = append(colors, field.String())
		case reflect.Struct:
			colors = appendStringFields(colors, field)
		}
	}
	return colors
}

// sgrRGB is a #rrggbb color as an SGR "r;g;b" triple.
func sgrRGB(hex string) (string, bool) {
	value, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if len(hex) != 7 || err != nil {
		return "", false
	}
	return strconv.Itoa(int(value>>16)) + ";" + strconv.Itoa(int(value>>8&0xff)) + ";" + strconv.Itoa(int(value&0xff)), true
}

// TestThemePreviewPaintsTheHighlightedPalette draws the card for a dark and
// a light preset while the live theme is another one, and checks every
// color the card uses comes from the highlighted palette, and that the
// card does use its surface and accent.
func TestThemePreviewPaintsTheHighlightedPalette(t *testing.T) {
	for _, highlighted := range []string{"gruvbox", "github-light"} {
		t.Run(highlighted, func(t *testing.T) {
			picker := livePicker("claude", highlighted)
			background := picker.Palette.Background
			palette := theme.Resolve(highlighted, theme.Palette{})
			allowed := previewColors(t, palette, background)
			card := strings.Join(picker.previewLines(60, 26, background), "\n")
			used := map[string]bool{}
			for _, match := range sgrColor.FindAllStringSubmatch(card, -1) {
				rgb := match[1] + ";" + match[2] + ";" + match[3]
				used[rgb] = true
				if !allowed[rgb] {
					t.Errorf("preview draws %s, which is not a %s color", rgb, highlighted)
				}
			}
			for _, color := range []string{theme.For(palette).Surface, palette.Accent} {
				if rgb, _ := sgrRGB(color); !used[rgb] {
					t.Errorf("preview never draws %s's %s", highlighted, color)
				}
			}
			if live, _ := sgrRGB(picker.Tokens.Surface); used[live] && !allowed[live] {
				t.Errorf("preview draws the live surface %s", live)
			}
			text := ansi.Strip(card)
			for _, want := range []string{"Preview · " + highlighted, "nova_dev", "@nova_dev", "20:15", "synthwave", "#pixelforge", "accent", palette.Accent} {
				if !strings.Contains(text, want) {
					t.Errorf("preview lacks %q:\n%s", want, text)
				}
			}
		})
	}
}

// TestThemePageLinesAreExactlyTheBodySize sweeps page sizes: every row is
// the page's width, there are exactly height rows, and nothing panics on a
// page too small for its chrome.
func TestThemePageLinesAreExactlyTheBodySize(t *testing.T) {
	picker := livePicker("claude", "dracula")
	for width := 1; width <= 200; width += 7 {
		for height := 1; height <= 40; height += 3 {
			lines := ThemePageLines(picker, width, height, picker.Palette.Background)
			if len(lines) != height {
				t.Fatalf("%dx%d: %d rows, want %d", width, height, len(lines), height)
			}
			for i, line := range lines {
				if got := ansi.StringWidth(line); got != width {
					t.Fatalf("%dx%d: row %d is %d cells: %q", width, height, i, got, ansi.Strip(line))
				}
			}
		}
	}
}

// TestThemePreviewDropsSectionsWholeOnShortCards checks a short card keeps
// the chat first and never draws half a section.
func TestThemePreviewDropsSectionsWholeOnShortCards(t *testing.T) {
	picker := livePicker("claude", "nord")
	for height := 0; height <= 30; height++ {
		lines := picker.previewLines(50, height, picker.Palette.Background)
		if len(lines) != height {
			t.Fatalf("height %d: %d rows", height, len(lines))
		}
		text := ansi.Strip(strings.Join(lines, "\n"))
		if height >= 2+len(previewChat)*3-1 && !strings.Contains(text, "SyntaxError") {
			t.Errorf("height %d: the chat is missing:\n%s", height, text)
		}
		if strings.Contains(text, "#pixelforge · ready") != strings.Contains(text, "gg, that palette is clean") {
			t.Errorf("height %d: the composer is drawn in part:\n%s", height, text)
		}
	}
}

// TestThemePageFooterDropsWholeHints narrows the theme page: its footer
// draws its key hints as keycaps, as the help bar does, and leaves out the
// lowest priority ones whole rather than cutting one; a hint too wide for
// the room gives way to a narrower one ranked below it.
func TestThemePageFooterDropsWholeHints(t *testing.T) {
	palette := theme.DefaultPalette()
	picker := ThemePicker{Names: []string{"alpha"}, Palette: palette, Tokens: theme.For(palette)}
	wants := map[int]string{
		52: "  ↑/↓ move  home/end jump  enter save  esc cancel   ",
		40: "  ↑/↓ move  enter save  esc cancel      ",
		26: "  enter save  esc cancel  ",
		12: "  ↑/↓ move  ",
		6:  "      ",
	}
	for width, want := range wants {
		lines := ThemePageLines(picker, width, themePickerFooterMinHeight, palette.Surface)
		footer := lines[len(lines)-1]
		if got := ansi.Strip(footer); got != want {
			t.Errorf("width %d: footer = %q, want %q", width, got, want)
		}
		if width >= 26 && !strings.Contains(footer, widget.StyledText(" enter ", picker.Tokens.AccentText, picker.Tokens.SurfaceHi, true)) {
			t.Errorf("width %d: footer does not draw enter as a keycap: %q", width, footer)
		}
	}
}
