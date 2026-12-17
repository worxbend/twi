package widget

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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

func TestThemePickerLinesFillThePageAndMarkTheActiveTheme(t *testing.T) {
	palette := theme.DefaultPalette()
	picker := ThemePicker{
		Names:      []string{"alpha", "beta", "custom"},
		Selected:   7, // out of range: drawn clamped onto the last entry
		ActiveName: "beta",
		Palette:    palette,
		Tokens:     theme.For(palette),
	}
	const width, height = 60, 8
	lines := ThemePickerLines(picker, width, height, palette.Background)
	wantPrefixes := []string{"Select a theme", "", "  alpha ", "  beta (active)", "❯ custom", "", "", "↑/↓ move"}
	if len(lines) != height {
		t.Fatalf("ThemePickerLines drew %d rows, want %d", len(lines), height)
	}
	for i, prefix := range wantPrefixes {
		row := ansi.Strip(lines[i])
		if termtext.Width(row) != width || !strings.HasPrefix(row, prefix) {
			t.Errorf("row %d = %q, want %d cells starting %q", i, row, width, prefix)
		}
	}
	// The unset custom palette draws dotted swatches, not solid blocks.
	if row := ansi.Strip(lines[4]); !strings.Contains(row, themeSwatchEmptyCell) || strings.Contains(row, themeSwatchCell) {
		t.Errorf("custom row = %q, want empty swatch cells", row)
	}
	if got := ThemePickerLines(picker, 0, height, palette.Background); got != nil {
		t.Errorf("ThemePickerLines at width 0 = %q, want nil", got)
	}
}
