package theme

import (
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

// nonTextContrast is the WCAG 1.4.11 floor for decoration a reader still has
// to make out, such as separators and track glyphs.
const nonTextContrast = 3.0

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

// Light reports whether p draws dark text on a light background: its
// background has the higher relative luminance. ok is false when either
// color does not parse, as in an unset custom palette.
func (p Palette) Light() (light, ok bool) {
	background, backgroundOK := parseHexColor(p.Background)
	foreground, foregroundOK := parseHexColor(p.Foreground)
	if !backgroundOK || !foregroundOK {
		return false, false
	}
	return relativeLuminance(background) > relativeLuminance(foreground), true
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
