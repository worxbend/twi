package app

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/theme"
)

// TestSiteDrift fails when site/index.html teaches a theme count, a key, a
// swatch, or a release note the code no longer has. The site may show a
// subset of keyBindings; it may not invent a chord.
func TestSiteDrift(t *testing.T) {
	page := readSiteIndex(t)
	presetCount := len(theme.PresetNames())

	t.Run("theme count", func(t *testing.T) {
		assertSiteThemeCount(t, page, presetCount)
	})
	t.Run("key rows", func(t *testing.T) {
		assertSiteKeyRows(t, page)
	})
	t.Run("swatches", func(t *testing.T) {
		assertSiteSwatches(t, page)
	})
	t.Run("release notes", func(t *testing.T) {
		assertSiteReleaseNotes(t, page)
	})
}

func readSiteIndex(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "site", "index.html")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

var (
	themeCountMention = regexp.MustCompile(`(\d+)\s+themes\b`)
	headingText       = regexp.MustCompile(`<h2>([^<]*)</h2>`)
	decimalRun        = regexp.MustCompile(`\d+`)
	keyrowBody        = regexp.MustCompile(`(?s)<div class="keyrow">(.*?)</div>`)
	kbdText           = regexp.MustCompile(`<kbd>([^<]*)</kbd>`)
	themeNameText     = regexp.MustCompile(`<div class="name">([^<]+)`)
	swatchColor       = regexp.MustCompile(`data-c="(#[0-9A-Fa-f]+)"`)
)

func assertSiteThemeCount(t *testing.T, page string, presetCount int) {
	t.Helper()
	mentions := themeCountMention.FindAllStringSubmatch(page, -1)
	if len(mentions) == 0 {
		t.Error("site never states how many themes it has")
	}
	for _, mention := range mentions {
		got, err := strconv.Atoi(mention[1])
		if err != nil {
			t.Fatalf("theme count %q: %v", mention[1], err)
		}
		if got != presetCount {
			t.Errorf("site says %d themes, want %d presets", got, presetCount)
		}
	}

	section, ok := htmlSection(page, "themes")
	if !ok {
		t.Fatal("missing #themes")
	}
	heading, ok := firstHeading(section)
	if !ok {
		t.Fatal("#themes has no h2")
	}
	number := decimalRun.FindString(heading)
	if number == "" {
		t.Errorf("themes heading %q does not state the preset count %d", heading, presetCount)
		return
	}
	got, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("themes heading count %q: %v", number, err)
	}
	if got != presetCount {
		t.Errorf("themes heading count = %d, want %d", got, presetCount)
	}
}

func assertSiteKeyRows(t *testing.T, page string) {
	t.Helper()
	rows := keyrowBody.FindAllStringSubmatch(page, -1)
	if len(rows) == 0 {
		t.Fatal("site has no key rows")
	}
	for _, row := range rows {
		chord, err := siteKeyChord(row[1])
		if err != nil {
			t.Error(err)
			continue
		}
		if !siteChordIsDocumented(chord) {
			t.Errorf("keyrow %q is not in keyBindings", chord)
		}
	}
}

func assertSiteSwatches(t *testing.T, page string) {
	t.Helper()
	section, ok := htmlSection(page, "themes")
	if !ok {
		t.Fatal("missing #themes")
	}
	cards := siteThemeCards(section)
	if len(cards) == 0 {
		t.Fatal("#themes has no swatch card")
	}
	presets := theme.Presets()
	for _, card := range cards {
		palette, ok := presets[card.name]
		if !ok {
			t.Errorf("theme card %q is not a preset", card.name)
			continue
		}
		want := siteSwatchRoles(palette)
		if len(card.colors) != len(want) {
			t.Errorf("theme %q has %d swatches, want %d", card.name, len(card.colors), len(want))
			continue
		}
		for i, got := range card.colors {
			if !strings.EqualFold(got, want[i]) {
				t.Errorf("theme %q swatch %d = %s, want %s", card.name, i, got, want[i])
			}
		}
	}
}

func assertSiteReleaseNotes(t *testing.T, page string) {
	t.Helper()
	section, ok := htmlSection(page, "whatsnew")
	if !ok {
		t.Fatal("missing #whatsnew")
	}
	if !strings.Contains(section, "CHANGELOG.md") {
		t.Error("what's new does not link to CHANGELOG.md")
	}
	if strings.Contains(section, "<h3>v") || strings.Contains(section, "v0.") {
		t.Error("what's new still copies release cards; link the changelog instead")
	}
}

func htmlSection(page, id string) (string, bool) {
	marker := `<section id="` + id + `"`
	start := strings.Index(page, marker)
	if start < 0 {
		return "", false
	}
	rest := page[start:]
	end := strings.Index(rest, "</section>")
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

func firstHeading(section string) (string, bool) {
	match := headingText.FindStringSubmatch(section)
	if match == nil {
		return "", false
	}
	return strings.TrimSpace(html.UnescapeString(match[1])), true
}

func siteKeyChord(row string) (string, error) {
	matches := kbdText.FindAllStringSubmatch(row, -1)
	if len(matches) == 0 {
		return "", fmt.Errorf("keyrow %q: no kbd", row)
	}
	kbds := make([]string, len(matches))
	for i, match := range matches {
		kbds[i] = strings.TrimSpace(html.UnescapeString(match[1]))
	}
	chord, ok := normalizeSiteKeyChord(kbds)
	if !ok {
		return "", fmt.Errorf("keyrow %q: not a documented chord shape", strings.Join(kbds, " "))
	}
	return chord, nil
}

// normalizeSiteKeyChord turns one keyrow's kbd texts into the chord the
// keymap table stores. "@" "tab" and "[" "]" are the two rows whose glyphs
// are not themselves the Keys string.
func normalizeSiteKeyChord(kbds []string) (string, bool) {
	switch {
	case len(kbds) == 1:
		return kbds[0], true
	case len(kbds) == 2 && kbds[0] == "@" && kbds[1] == "tab":
		return "@+tab", true
	case len(kbds) == 2 && kbds[0] == "[" && kbds[1] == "]":
		return "[/]", true
	default:
		return "", false
	}
}

func siteChordIsDocumented(chord string) bool {
	if _, ok := bindingForKeys(chord); ok {
		return true
	}
	for _, binding := range widget.KeyBindings {
		if slashSeparatedAlternative(binding.Keys, chord) {
			return true
		}
	}
	return false
}

// slashSeparatedAlternative reports whether chord is one option inside a
// Keys value such as "i/o". "[/]" and "</>" use the slash as the chord
// itself, so they are not alternative lists.
func slashSeparatedAlternative(keys, chord string) bool {
	if keys == "[/]" || keys == "</>" || !strings.Contains(keys, "/") {
		return false
	}
	for _, alt := range strings.Split(keys, "/") {
		if alt == chord {
			return true
		}
	}
	return false
}

type siteThemeCard struct {
	name   string
	colors []string
}

func siteThemeCards(section string) []siteThemeCard {
	var cards []siteThemeCard
	for _, line := range strings.Split(section, "\n") {
		if !strings.Contains(line, `class="theme"`) {
			continue
		}
		nameMatch := themeNameText.FindStringSubmatch(line)
		name := ""
		if nameMatch != nil {
			name = strings.TrimSpace(nameMatch[1])
		}
		var colors []string
		for _, color := range swatchColor.FindAllStringSubmatch(line, -1) {
			colors = append(colors, color[1])
		}
		cards = append(cards, siteThemeCard{name: name, colors: colors})
	}
	return cards
}

// siteSwatchRoles is the order of data-c spans on a theme card. The strip
// shows background, surface, text, accent, and the three status colors.
// Muted and Border stay off the card.
func siteSwatchRoles(palette theme.Palette) []string {
	return []string{
		palette.Background,
		palette.Surface,
		palette.Foreground,
		palette.Accent,
		palette.Success,
		palette.Warning,
		palette.Error,
	}
}
