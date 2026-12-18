package theme

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestPresetNamesListsEveryBuiltInInStableOrder(t *testing.T) {
	want := []string{
		"abyss", "amber-crt", "arctic-neon", "ayu-dark", "ayu-mirage",
		"blood-moon", "btop", "bullion", "carbon", "catppuccin-frappe",
		"catppuccin-latte", "catppuccin-macchiato", "catppuccin-mocha",
		"claude", "cobalt2", "codex", "cyberpunk", "deep-ocean", "dracula",
		"emerald-noir", "everforest", "github-light", "gruvbox",
		"gruvbox-light", "horizon", "hotline", "kanagawa", "magma",
		"matrix", "midnight-ember", "mint-noir", "mono", "monokai",
		"neon-tokyo", "night-owl", "nightfox", "nord", "obsidian",
		"oceanic-next", "one-dark", "orchid", "palenight", "plasma",
		"rose-pine", "rose-pine-dawn", "rose-pine-moon", "ruby", "sapphire",
		"solarized-dark", "solarized-light", "spectre", "synthwave-84",
		"tokyo-night", "toxic", "ultraviolet", "vaporwave", "zenburn",
	}
	got := PresetNames()
	if len(got) != len(want) {
		t.Fatalf("PresetNames() = %v (%d), want %v (%d)", got, len(got), want, len(want))
	}
	for i, name := range want {
		if got[i] != name {
			t.Fatalf("PresetNames()[%d] = %q, want %q", i, got[i], name)
		}
	}
}

// Every role must be a parseable hex color: an unset or malformed field would
// reach lipgloss as an unknown color and render as the terminal's default,
// silently dropping that role's meaning instead of failing loudly.
func TestPresetPalettesFillEveryRoleWithValidHex(t *testing.T) {
	for _, name := range PresetNames() {
		palette := Presets()[name]
		if palette == (Palette{}) {
			t.Fatalf("preset %q has zero-value palette", name)
		}
		for role, color := range paletteRoles(palette) {
			if _, ok := parseHexColor(color); !ok {
				t.Fatalf("preset %q has invalid %s %q", name, role, color)
			}
		}
	}
}

// publishedSurfaceExceptions records presets whose own upstream scheme pairs
// its body text with its panel color below the text bar. Solarized Dark's
// base0 on base02 measures 4.11 by the scheme's definition, so twi keeps the
// published pairing rather than inventing a different Solarized. New presets
// must not join this list.
var publishedSurfaceExceptions = map[string]float64{
	"solarized-dark": 4.0,
}

// Body text has to clear the same contrast bar ContrastCorrectedForeground
// enforces for derived colors, on the canvas and on raised panes alike.
// Muted is deliberately excluded: several upstream schemes publish a
// low-contrast comment color, and twi keeps their identity rather than
// substituting its own.
func TestPresetForegroundsAreReadableOnBackgroundAndSurface(t *testing.T) {
	for _, name := range PresetNames() {
		palette := Presets()[name]
		foreground, _ := parseHexColor(palette.Foreground)
		for role, color := range map[string]string{
			"background": palette.Background,
			"surface":    palette.Surface,
		} {
			want := minimumTextContrast
			if floor, ok := publishedSurfaceExceptions[name]; ok && role == "surface" {
				want = floor
			}
			behind, _ := parseHexColor(color)
			if got := contrastRatio(foreground, behind); got < want {
				t.Fatalf("preset %q foreground contrast on %s = %.2f, want >= %.2f", name, role, got, want)
			}
		}
	}
}

// The accent paints the status bar and every focus rail, so it has to be
// visible against the canvas rather than blending into it. 3.0 is the
// large-text/graphical-object bar, which is what an accent fill is.
func TestPresetAccentsStandOutFromTheirBackground(t *testing.T) {
	const minimumAccentContrast = 3.0
	for _, name := range PresetNames() {
		palette := Presets()[name]
		accent, _ := parseHexColor(palette.Accent)
		background, _ := parseHexColor(palette.Background)
		if got := contrastRatio(accent, background); got < minimumAccentContrast {
			t.Fatalf("preset %q accent contrast = %.2f, want >= %.2f", name, got, minimumAccentContrast)
		}
	}
}

func TestPresetPalettesAreDistinct(t *testing.T) {
	seen := make(map[Palette]string, len(presets))
	for _, name := range PresetNames() {
		palette := Presets()[name]
		if other, ok := seen[palette]; ok {
			t.Fatalf("presets %q and %q are the same palette", other, name)
		}
		seen[palette] = name
	}
}

func paletteRoles(palette Palette) map[string]string {
	return map[string]string{
		"background": palette.Background,
		"foreground": palette.Foreground,
		"accent":     palette.Accent,
		"muted":      palette.Muted,
		"border":     palette.Border,
		"surface":    palette.Surface,
		"warning":    palette.Warning,
		"error":      palette.Error,
		"success":    palette.Success,
	}
}

func TestDefaultPaletteIsClaudePreset(t *testing.T) {
	if got, want := DefaultPalette(), Presets()["claude"]; got != want {
		t.Fatalf("DefaultPalette() = %+v, want %+v", got, want)
	}
}

func TestResolvePaletteKnownPreset(t *testing.T) {
	got, ok := ResolvePalette("Nord", Palette{})
	if !ok {
		t.Fatal("ResolvePalette(\"Nord\", ...) ok = false, want true")
	}
	if want := Presets()["nord"]; got != want {
		t.Fatalf("ResolvePalette(\"Nord\", ...) = %+v, want %+v", got, want)
	}
}

func TestResolvePaletteCustom(t *testing.T) {
	custom := Palette{Background: "#010101", Foreground: "#fefefe"}
	got, ok := ResolvePalette("custom", custom)
	if !ok || got != custom {
		t.Fatalf("ResolvePalette(\"custom\", %+v) = (%+v, %v), want (%+v, true)", custom, got, ok, custom)
	}
}

// T-188: a hand-edited custom color reaches lipgloss as #rrggbb. lipgloss
// reads a bare "fff" as no color and a bare "123456" as ANSI 123, and an
// invalid value is left unstyled, the same as an unset one.
func TestResolvePaletteCustomNormalizesColors(t *testing.T) {
	custom := Palette{
		Background: "123456",
		Foreground: " #ABCDEF ",
		Accent:     "fff",
		Muted:      "blue",
		Border:     "  ",
		Surface:    "12",
	}
	want := Palette{Background: "#123456", Foreground: "#abcdef", Accent: "#ffffff"}

	got, ok := ResolvePalette("custom", custom)

	if !ok || got != want {
		t.Fatalf("ResolvePalette(\"custom\", %+v) = (%+v, %v), want (%+v, true)", custom, got, ok, want)
	}
}

func TestNormalizePaletteNamesInvalidRolesInFieldOrder(t *testing.T) {
	custom := Palette{Background: "#000", Accent: "blue", Surface: "12", Success: "#+fffff", Error: ""}

	_, invalid := NormalizePalette(custom)

	if want := []string{"accent", "surface", "success"}; !slices.Equal(invalid, want) {
		t.Fatalf("NormalizePalette(%+v) invalid = %q, want %q", custom, invalid, want)
	}
}

func TestResolvePaletteUnknownFallsBackToDefault(t *testing.T) {
	got, ok := ResolvePalette("not-a-theme", Palette{})
	if ok {
		t.Fatal("ResolvePalette(\"not-a-theme\", ...) ok = true, want false")
	}
	if want := DefaultPalette(); got != want {
		t.Fatalf("ResolvePalette(\"not-a-theme\", ...) = %+v, want %+v", got, want)
	}
}

func TestContrastCorrectedForegroundKeepsReadableColor(t *testing.T) {
	got := ContrastCorrectedForeground("#00d1ff", "#111018", "#f6f2ff")
	if want := "#00d1ff"; got != want {
		t.Fatalf("color = %q, want %q", got, want)
	}
}

func TestContrastCorrectedForegroundUsesFallbackForLowContrastColor(t *testing.T) {
	got := ContrastCorrectedForeground("#111111", "#111018", "#f6f2ff")
	if want := "#f6f2ff"; got != want {
		t.Fatalf("color = %q, want %q", got, want)
	}
}

func TestContrastCorrectedForegroundHandlesInvalidInput(t *testing.T) {
	got := ContrastCorrectedForeground("not-a-color", "#111018", "#f6f2ff")
	if want := "#f6f2ff"; got != want {
		t.Fatalf("color = %q, want %q", got, want)
	}
}

func TestNormalizeHexAcceptsParserFormsAsCanonicalHex(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
		ok    bool
	}{
		{name: "short with hash", input: "#fff", want: "#ffffff", ok: true},
		{name: "short bare", input: "fff", want: "#ffffff", ok: true},
		{name: "long with hash", input: "#ffffff", want: "#ffffff", ok: true},
		{name: "long bare upper case", input: "ABCDEF", want: "#abcdef", ok: true},
		{name: "surrounding space", input: " #abc ", want: "#aabbcc", ok: true},
		{name: "sign after hash", input: "#+fffff", ok: false},
		{name: "double hash", input: "##fff", ok: false},
		{name: "four digits", input: "#ffff", ok: false},
		{name: "seven digits", input: "#1234567", ok: false},
		{name: "colour name", input: "blue", ok: false},
		{name: "empty", input: "", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := NormalizeHex(tt.input)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("NormalizeHex(%q) = %q, %v; want %q, %v", tt.input, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestGradientInterpolatesEndpointsAndMidpoint(t *testing.T) {
	got := Gradient("#ff8000", "#00c0ff", 3)
	want := []string{"#ff8000", "#80a080", "#00c0ff"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Gradient() = %v, want %v", got, want)
	}
}

func TestGradientDegradesSafelyForInvalidCustomColors(t *testing.T) {
	got := Gradient("accent", "#ffffff", 2)
	want := []string{"accent", "accent"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Gradient() = %v, want %v", got, want)
	}
}

func TestSeamlessGradientMirrorsBothSidesAndClosesItsLoop(t *testing.T) {
	for _, steps := range []int{1, 2, 3, 8, 9} {
		colors := SeamlessGradient("#ff0000", "#0000ff", steps)
		if len(colors) != steps {
			t.Fatalf("SeamlessGradient(..., %d) length = %d, want %d", steps, len(colors), steps)
		}
		if colors[0] != colors[len(colors)-1] {
			t.Fatalf("SeamlessGradient(..., %d) endpoints = %q and %q, want a closed loop", steps, colors[0], colors[len(colors)-1])
		}
		for left, right := 0, len(colors)-1; left < right; left, right = left+1, right-1 {
			if colors[left] != colors[right] {
				t.Fatalf("SeamlessGradient(..., %d) is not mirrored at %d/%d: %q != %q", steps, left, right, colors[left], colors[right])
			}
		}
	}

	colors := SeamlessGradient("#ff0000", "#0000ff", 8)
	if colors[3] != "#0000ff" || colors[4] != "#0000ff" {
		t.Fatalf("even seamless gradient center = %q/%q, want the end color at both center cells", colors[3], colors[4])
	}
}

func TestDarkenAdjustsValidColorsAndPreservesInvalidValues(t *testing.T) {
	if got, want := Darken("#204060", 0.25), "#183048"; got != want {
		t.Fatalf("Darken() = %q, want %q", got, want)
	}
	if got, want := Darken("#204060", -1), "#204060"; got != want {
		t.Fatalf("Darken() with negative amount = %q, want %q", got, want)
	}
	if got, want := Darken("custom-background", 0.25), "custom-background"; got != want {
		t.Fatalf("Darken() invalid value = %q, want %q", got, want)
	}
}

type readableTintCase struct {
	name    string
	base    string
	toward  string
	against []string
	floor   float64
	want    string
}

func TestReadableTintStepsByTenthsUntilTheFloor(t *testing.T) {
	tests := append(readableTintStepCases(), readableTintEdgeCases()...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := readableTint(tt.base, tt.toward, tt.against, tt.floor)
			if got != tt.want {
				t.Fatalf("readableTint(%q, %q, %q, %v) = %q, want %q", tt.base, tt.toward, tt.against, tt.floor, got, tt.want)
			}
		})
	}
}

func readableTintStepCases() []readableTintCase {
	return []readableTintCase{
		{
			name:    "already readable returns canonical base",
			base:    "#000",
			toward:  "#ffffff",
			against: []string{"#ffffff"},
			floor:   4.5,
			want:    "#000000",
		},
		{
			name:    "first tenth that clears the floor",
			base:    "#888888",
			toward:  "#000000",
			against: []string{"#ffffff"},
			floor:   4.5,
			want:    "#6d6d6d",
		},
		{
			name:    "every background must clear",
			base:    "#eeeeee",
			toward:  "#000000",
			against: []string{"#ffffff", "#cccccc"},
			floor:   4.5,
			want:    "#474747",
		},
		{
			name:    "tenth that lands on toward is canonical",
			base:    "#ffffff",
			toward:  "000",
			against: []string{"#ffffff"},
			floor:   21,
			want:    "#000000",
		},
		{
			name:    "no tenth clears so the original toward is kept",
			base:    "#ffffff",
			toward:  "010101",
			against: []string{"#ffffff"},
			floor:   21,
			want:    "010101",
		},
	}
}

func readableTintEdgeCases() []readableTintCase {
	return []readableTintCase{
		{
			name:    "invalid base",
			base:    "nope",
			toward:  "#000000",
			against: []string{"#ffffff"},
			floor:   4.5,
			want:    "nope",
		},
		{
			name:    "invalid toward",
			base:    "#fff",
			toward:  "nope",
			against: []string{"#ffffff"},
			floor:   4.5,
			want:    "#fff",
		},
		{
			name:    "invalid background",
			base:    "#000000",
			toward:  "#ffffff",
			against: []string{"#ffffff", "nope"},
			floor:   4.5,
			want:    "#000000",
		},
		{
			name:    "no backgrounds returns canonical base",
			base:    "#abc",
			toward:  "#000000",
			against: nil,
			floor:   4.5,
			want:    "#aabbcc",
		},
	}
}

func TestContrastReportsParsedPairsAndOneForInvalidHex(t *testing.T) {
	left, _ := parseHexColor("#000000")
	right, _ := parseHexColor("#ffffff")
	if got, want := Contrast("#000", "fff"), contrastRatio(left, right); got != want {
		t.Fatalf("Contrast(%q, %q) = %v, want %v", "#000", "fff", got, want)
	}
	if got, want := Contrast("#ffffff", "#000000"), Contrast("#000000", "#ffffff"); got != want {
		t.Fatalf("Contrast is not symmetric: %v vs %v", got, want)
	}
	if got := Contrast("nope", "#ffffff"); got != 1 {
		t.Fatalf("Contrast(%q, %q) = %v, want 1", "nope", "#ffffff", got)
	}
	if got := Contrast("#ffffff", "nope"); got != 1 {
		t.Fatalf("Contrast(%q, %q) = %v, want 1", "#ffffff", "nope", got)
	}
}

func TestIdentityColorIsStableDistinctAndReadable(t *testing.T) {
	palette := DefaultPalette()
	backgrounds := []string{palette.Background, palette.Surface}
	alice := IdentityColor("Alice", backgrounds, palette.Foreground)
	if got := IdentityColor("alice", backgrounds, palette.Foreground); got != alice {
		t.Fatalf("case-normalized identity color = %q, want stable %q", got, alice)
	}
	bob := IdentityColor("bob", backgrounds, palette.Foreground)
	if bob == alice {
		t.Fatalf("different identities shared color %q", alice)
	}
	color, ok := parseHexColor(alice)
	if !ok {
		t.Fatalf("identity color %q is not valid hex", alice)
	}
	for _, value := range backgrounds {
		background, ok := parseHexColor(value)
		if !ok {
			t.Fatalf("test background %q is not valid hex", value)
		}
		if ratio := contrastRatio(color, background); ratio < minimumTextContrast {
			t.Fatalf("identity color contrast against %q = %.2f, want >= %.2f", value, ratio, minimumTextContrast)
		}
	}
	if got := IdentityColor("", backgrounds, palette.Foreground); got != palette.Foreground {
		t.Fatalf("empty identity color = %q, want fallback %q", got, palette.Foreground)
	}
}

func TestPaletteLightFollowsBackgroundLuminance(t *testing.T) {
	cases := []struct {
		name      string
		palette   Palette
		light, ok bool
	}{
		{"claude", Presets()["claude"], false, true},
		{"github-light", Presets()["github-light"], true, true},
		{"mono", Presets()["mono"], false, true},
		{"unset custom", Palette{}, false, false},
		{"half set", Palette{Background: "#ffffff"}, false, false},
	}
	for _, c := range cases {
		light, ok := c.palette.Light()
		if light != c.light || ok != c.ok {
			t.Errorf("%s: Light() = %v, %v, want %v, %v", c.name, light, ok, c.light, c.ok)
		}
	}
	for _, name := range PresetNames() {
		light, ok := Presets()[name].Light()
		if !ok {
			t.Errorf("preset %s: Light() did not parse its colors", name)
		}
		if strings.HasSuffix(name, "-light") && !light {
			t.Errorf("preset %s is named light but Light() = false", name)
		}
	}
}
