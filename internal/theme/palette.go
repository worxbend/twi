package theme

import (
	"hash/fnv"
	"math"
	"strconv"
	"strings"
)

type Palette struct {
	Background string
	Foreground string
	Accent     string
	Muted      string
	Border     string
	Surface    string
	Warning    string
	Error      string
	Success    string
}

// DefaultThemeName is the preset name of twi's default theme, so packages
// that need the name (config defaults) and packages that need the palette
// cannot drift apart on a rename.
const DefaultThemeName = "claude"

// ThemeCustom names the theme that takes its colors from the theme_custom_*
// settings rather than from a preset. Config validation, `twi profile` and
// the theme settings view all offer it after the presets.
const ThemeCustom = "custom"

// DefaultPalette returns the "claude" preset, twi's default theme.
//
// It reads the palette straight from the variable the preset map is built
// from. Looking it up by name used to mean the function could come up empty --
// a typo in the map key, a preset renamed -- and it answered that by panicking
// at startup, which is the opposite of what ResolvePalette promises callers:
// an unknown theme name warns and falls back, it never stops the program.
// Returning the value the compiler already guarantees exists removes both the
// lookup and the panic.
func DefaultPalette() Palette {
	return claudePalette
}

// ResolvePalette returns the named preset, or custom when name is "custom".
// Unknown names fall back to DefaultPalette with ok=false so callers can warn
// without failing startup, matching the config package's lenient-fallback
// style for unrecognized flat-config values. The custom palette comes back
// normalized by NormalizePalette.
func ResolvePalette(name string, custom Palette) (Palette, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == ThemeCustom {
		normalized, _ := NormalizePalette(custom)
		return normalized, true
	}
	if palette, ok := presets[name]; ok {
		return palette, true
	}
	return DefaultPalette(), false
}

const minimumTextContrast = 4.5

// ContrastCorrectedForeground returns a foreground color that is readable on
// background. Invalid foreground values return fallback unchanged.
func ContrastCorrectedForeground(foreground, background, fallback string) string {
	fg, ok := parseHexColor(foreground)
	if !ok {
		return fallback
	}
	bg, ok := parseHexColor(background)
	if !ok {
		return canonicalHex(fg)
	}
	if contrastRatio(fg, bg) >= minimumTextContrast {
		return canonicalHex(fg)
	}

	if candidate, ok := parseHexColor(fallback); ok && contrastRatio(candidate, bg) >= minimumTextContrast {
		return canonicalHex(candidate)
	}

	white := rgb{r: 255, g: 255, b: 255}
	black := rgb{}
	if contrastRatio(black, bg) > contrastRatio(white, bg) {
		return canonicalHex(black)
	}
	return canonicalHex(white)
}

// Contrast reports the WCAG contrast ratio of two hex colors. The ratio is
// symmetric and at least 1 for any pair this package can parse. A color it
// cannot parse yields 1, so a floor check treats that pair as unreadable
// instead of as a computed ratio.
func Contrast(a, b string) float64 {
	left, leftOK := parseHexColor(a)
	right, rightOK := parseHexColor(b)
	if !leftOK || !rightOK {
		return 1
	}
	return contrastRatio(left, right)
}

type rgb struct {
	r uint8
	g uint8
	b uint8
}

func parseHexColor(value string) (rgb, bool) {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "#")
	if len(value) == 3 {
		value = string([]byte{
			value[0], value[0],
			value[1], value[1],
			value[2], value[2],
		})
	}
	if len(value) != 6 {
		return rgb{}, false
	}

	parsed, err := strconv.ParseUint(value, 16, 32)
	if err != nil {
		return rgb{}, false
	}
	return rgb{
		r: uint8(parsed >> 16),
		g: uint8(parsed >> 8),
		b: uint8(parsed),
	}, true
}

// canonicalHex formats color as #rrggbb. Mix and IdentityColor call this for
// every candidate, so the formatting stays a fixed buffer instead of fmt.
func canonicalHex(color rgb) string {
	const digits = "0123456789abcdef"
	var buf [7]byte
	buf[0] = '#'
	buf[1] = digits[color.r>>4]
	buf[2] = digits[color.r&0x0f]
	buf[3] = digits[color.g>>4]
	buf[4] = digits[color.g&0x0f]
	buf[5] = digits[color.b>>4]
	buf[6] = digits[color.b&0x0f]
	return string(buf[:])
}

// NormalizeHex reports whether value is a color this package parses (#rgb,
// rgb, #rrggbb or rrggbb, surrounding space ignored) and returns it as
// #rrggbb. Callers that store a color should store the normalized form:
// lipgloss reads a bare "fff" as no color and a bare "123456" as an ANSI index.
func NormalizeHex(value string) (string, bool) {
	color, ok := parseHexColor(value)
	if !ok {
		return "", false
	}
	return canonicalHex(color), true
}

// NormalizePalette returns p with every color in #rrggbb form, the form
// lipgloss reads as the color a hand-edited value spells. A blank color stays
// blank, which renders unstyled. A color NormalizeHex rejects becomes blank
// too, so it renders like an unset one instead of as no color or an ANSI
// index; its role name (e.g. "accent") is returned in invalid, in field
// order, so a caller can warn.
func NormalizePalette(p Palette) (normalized Palette, invalid []string) {
	for _, role := range p.roles() {
		if strings.TrimSpace(*role.color) == "" {
			*role.color = ""
			continue
		}
		hex, ok := NormalizeHex(*role.color)
		if !ok {
			invalid = append(invalid, role.name)
		}
		*role.color = hex
	}
	return p, invalid
}

// paletteRole names one Palette field so NormalizePalette can walk them all.
type paletteRole struct {
	name  string
	color *string
}

func (p *Palette) roles() []paletteRole {
	return []paletteRole{
		{"background", &p.Background},
		{"foreground", &p.Foreground},
		{"accent", &p.Accent},
		{"muted", &p.Muted},
		{"border", &p.Border},
		{"surface", &p.Surface},
		{"warning", &p.Warning},
		{"error", &p.Error},
		{"success", &p.Success},
	}
}

// Gradient returns steps colors interpolated between start and end. Invalid
// endpoints degrade to the original start value so visual enhancements never
// make a custom theme unusable.
func Gradient(start, end string, steps int) []string {
	if steps <= 0 {
		return nil
	}
	from, fromOK := parseHexColor(start)
	to, toOK := parseHexColor(end)
	colors := make([]string, steps)
	if !fromOK || !toOK {
		for i := range colors {
			colors[i] = start
		}
		return colors
	}
	if steps == 1 {
		colors[0] = canonicalHex(from)
		return colors
	}
	for i := range colors {
		fraction := float64(i) / float64(steps-1)
		colors[i] = canonicalHex(rgb{
			r: interpolateComponent(from.r, to.r, fraction),
			g: interpolateComponent(from.g, to.g, fraction),
			b: interpolateComponent(from.b, to.b, fraction),
		})
	}
	return colors
}

// SeamlessGradient returns a mirrored start-to-end-to-start palette. The
// first and last entries match, so consumers can rotate through the palette
// without exposing a hard end-to-start seam at the wrap point.
func SeamlessGradient(start, end string, steps int) []string {
	if steps <= 0 {
		return nil
	}
	forwardLength := steps/2 + steps%2
	forward := Gradient(start, end, forwardLength)
	colors := make([]string, 0, steps)
	colors = append(colors, forward...)

	reverseStart := len(forward) - 1
	if steps%2 == 1 {
		reverseStart--
	}
	for index := reverseStart; index >= 0; index-- {
		colors = append(colors, forward[index])
	}
	return colors
}

// Darken reduces a valid hex color's RGB components by amount. Amount is
// clamped to [0,1], and invalid custom-theme values are returned unchanged so
// decorative canvas treatment cannot make a theme unusable.
func Darken(color string, amount float64) string {
	parsed, ok := parseHexColor(color)
	if !ok {
		return color
	}
	amount = min(max(amount, 0), 1)
	factor := 1 - amount
	return canonicalHex(rgb{
		r: uint8(math.Round(float64(parsed.r) * factor)),
		g: uint8(math.Round(float64(parsed.g) * factor)),
		b: uint8(math.Round(float64(parsed.b) * factor)),
	})
}

// Mix blends overlay into base by amount, where 0 returns base unchanged and
// 1 returns overlay. Invalid hex values return base unchanged, matching
// Darken's rule that a broken custom-theme color degrades the decoration
// instead of the whole UI.
//
// It exists for tinting a surface with a user's identity color: at a low
// amount the result stays a background (text drawn on it keeps its contrast)
// while still carrying enough hue to be recognizable as that user.
func Mix(base, overlay string, amount float64) string {
	baseRGB, ok := parseHexColor(base)
	if !ok {
		return base
	}
	overlayRGB, ok := parseHexColor(overlay)
	if !ok {
		return base
	}
	amount = min(max(amount, 0), 1)
	blend := func(a, b uint8) uint8 {
		return uint8(math.Round(float64(a)*(1-amount) + float64(b)*amount))
	}
	return canonicalHex(rgb{
		r: blend(baseRGB.r, overlayRGB.r),
		g: blend(baseRGB.g, overlayRGB.g),
		b: blend(baseRGB.b, overlayRGB.b),
	})
}

// readableTint walks base toward toward in tenths of Mix until the blend
// meets minRatio on every background. Tenths stay on blends Mix already
// publishes, rather than an arbitrary point on the line. A base that already
// meets the bar comes back canonicalized. A hex this package cannot parse
// comes back as base, the same degrade Mix and Darken use. When no tenth
// meets the bar, the original toward is returned.
func readableTint(base, toward string, against []string, minRatio float64) string {
	baseColor, baseOK := parseHexColor(base)
	if !baseOK {
		return base
	}
	if _, towardOK := parseHexColor(toward); !towardOK {
		return base
	}
	backgrounds, ok := parseBackgrounds(against)
	if !ok {
		return base
	}
	if meetsContrast(baseColor, backgrounds, minRatio) {
		return canonicalHex(baseColor)
	}
	const tenths = 10
	for step := 1; step <= tenths; step++ {
		blended := Mix(base, toward, float64(step)/tenths)
		blendedColor, blendedOK := parseHexColor(blended)
		if blendedOK && meetsContrast(blendedColor, backgrounds, minRatio) {
			return blended
		}
	}
	return toward
}

func parseBackgrounds(colors []string) ([]rgb, bool) {
	parsed := make([]rgb, len(colors))
	for i, color := range colors {
		background, ok := parseHexColor(color)
		if !ok {
			return nil, false
		}
		parsed[i] = background
	}
	return parsed, true
}

func meetsContrast(foreground rgb, backgrounds []rgb, minRatio float64) bool {
	for _, background := range backgrounds {
		if contrastRatio(foreground, background) < minRatio {
			return false
		}
	}
	return true
}

// IdentityColor returns a deterministic, random-looking color for identity
// that meets text contrast against every valid background when possible. It
// keeps nickname colors stable across frames and sessions without mutable UI
// state. Empty identities and impossible custom palettes use fallback.
func IdentityColor(identity string, backgrounds []string, fallback string) string {
	identity = strings.ToLower(strings.TrimSpace(identity))
	if identity == "" {
		return fallback
	}
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(identity))
	hash := hasher.Sum64()
	hue := float64(hash%360) / 360
	saturation := 0.62 + float64((hash>>12)%18)/100

	parsedBackgrounds := make([]rgb, 0, len(backgrounds))
	lightCanvas := false
	for _, value := range backgrounds {
		background, ok := parseHexColor(value)
		if !ok {
			continue
		}
		parsedBackgrounds = append(parsedBackgrounds, background)
		if relativeLuminance(background) > 0.45 {
			lightCanvas = true
		}
	}
	if len(parsedBackgrounds) == 0 {
		return fallback
	}

	lightnesses := []float64{0.68, 0.74, 0.80, 0.86}
	if lightCanvas {
		lightnesses = []float64{0.34, 0.28, 0.22, 0.16}
	}
	for _, lightness := range lightnesses {
		candidate := hslColor(hue, saturation, lightness)
		readable := true
		for _, background := range parsedBackgrounds {
			if contrastRatio(candidate, background) < minimumTextContrast {
				readable = false
				break
			}
		}
		if readable {
			return canonicalHex(candidate)
		}
	}
	return fallback
}

func hslColor(hue, saturation, lightness float64) rgb {
	c := (1 - math.Abs(2*lightness-1)) * saturation
	h := hue * 6
	x := c * (1 - math.Abs(math.Mod(h, 2)-1))
	var r, g, b float64
	switch {
	case h < 1:
		r, g = c, x
	case h < 2:
		r, g = x, c
	case h < 3:
		g, b = c, x
	case h < 4:
		g, b = x, c
	case h < 5:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := lightness - c/2
	return rgb{
		r: uint8(math.Round((r + m) * 255)),
		g: uint8(math.Round((g + m) * 255)),
		b: uint8(math.Round((b + m) * 255)),
	}
}

func interpolateComponent(start, end uint8, fraction float64) uint8 {
	return uint8(math.Round(float64(start) + (float64(end)-float64(start))*fraction))
}

func contrastRatio(a, b rgb) float64 {
	la := relativeLuminance(a)
	lb := relativeLuminance(b)
	light := max(la, lb)
	dark := min(la, lb)
	return (light + 0.05) / (dark + 0.05)
}

func relativeLuminance(color rgb) float64 {
	return 0.2126*linearSRGB[color.r] + 0.7152*linearSRGB[color.g] + 0.0722*linearSRGB[color.b]
}

// linearSRGB is the WCAG sRGB linearization of every 8-bit channel.
// Contrast checks used to call math.Pow once per channel per candidate.
var linearSRGB = func() (table [256]float64) {
	for channel := range table {
		table[channel] = linearizeSRGB(uint8(channel))
	}
	return table
}()

func linearizeSRGB(component uint8) float64 {
	value := float64(component) / 255
	if value <= 0.04045 {
		return value / 12.92
	}
	return math.Pow((value+0.055)/1.055, 2.4)
}
