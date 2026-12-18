package theme

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// configDocThemeHeading starts the theme list in docs/config.md. The list is
// the run of bullets after it, up to the first blank line.
const configDocThemeHeading = "Theme names (`theme_name`)"

var (
	backtickedThemeName = regexp.MustCompile("`([a-z0-9-]+)`")
	presetCountMention  = regexp.MustCompile(`(\d+) presets`)
)

// TestConfigDocListsEveryPreset fails when the theme names docs/config.md
// lists drift from the built-in presets: a preset left out, a name that is
// not a preset, a name listed twice, a preset filed under Dark or Light
// against its own background, or a stated count that is not the preset count.
func TestConfigDocListsEveryPreset(t *testing.T) {
	heading, groups := configDocThemeList(t)
	presets := Presets()
	if match := presetCountMention.FindStringSubmatch(heading); match == nil || match[1] != strconv.Itoa(len(presets)) {
		t.Errorf("config.md theme heading %q does not state the preset count %d", heading, len(presets))
	}
	listed := make(map[string]bool, len(presets))
	for _, group := range []string{"Dark", "Light"} {
		matches := backtickedThemeName.FindAllStringSubmatch(groups[group], -1)
		if len(matches) == 0 {
			t.Errorf("config.md lists no %s themes", group)
		}
		for _, match := range matches {
			name := match[1]
			palette, ok := presets[name]
			if !ok {
				t.Errorf("config.md lists %s theme %q, which is not a preset", group, name)
				continue
			}
			if listed[name] {
				t.Errorf("config.md lists %q twice", name)
			}
			listed[name] = true
			if got := backgroundGroup(palette); got != group {
				t.Errorf("config.md files %q under %s, but its background is %s", name, group, got)
			}
		}
	}
	for _, name := range PresetNames() {
		if !listed[name] {
			t.Errorf("config.md does not list preset %q", name)
		}
	}
}

// configDocThemeList returns the heading line of the theme list in
// docs/config.md and each bullet's text after its label, keyed by the label
// ("Dark", "Light"). A bullet without a colon, such as `custom`, has no label
// and is left out.
func configDocThemeList(t *testing.T) (string, map[string]string) {
	t.Helper()
	path := filepath.Join("..", "..", "docs", "config.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	_, rest, ok := strings.Cut(string(raw), "\n"+configDocThemeHeading)
	if !ok {
		t.Fatalf("%s has no %q list", path, configDocThemeHeading)
	}
	heading, body, _ := strings.Cut(rest, "\n")
	list, _, _ := strings.Cut(strings.TrimLeft(body, "\n"), "\n\n")
	groups := make(map[string]string)
	for _, bullet := range strings.Split("\n"+list, "\n- ")[1:] {
		if label, text, ok := strings.Cut(bullet, ":"); ok {
			groups[label] = text
		}
	}
	return configDocThemeHeading + heading, groups
}

// backgroundGroup is "Light" for a palette whose background is brighter than
// mid-grey, and "Dark" otherwise.
func backgroundGroup(palette Palette) string {
	if color, ok := parseHexColor(palette.Background); ok && relativeLuminance(color) > 0.5 {
		return "Light"
	}
	return "Dark"
}
