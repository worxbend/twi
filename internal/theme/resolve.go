package theme

// Resolve returns the palette a configured theme name selects: the named
// preset, or custom normalized when name is "custom". An unknown name falls
// back to DefaultPalette, as ResolvePalette does; callers that want to warn
// about it ask Names instead.
func Resolve(name string, custom Palette) Palette {
	palette, _ := ResolvePalette(name, custom)
	return palette
}

// Names lists every value theme_name accepts: the presets in stable order,
// then the custom palette.
func Names() []string {
	return append(PresetNames(), ThemeCustom)
}

// CustomColorWarnings returns one warning per custom color that is not a hex
// color. ResolvePalette leaves such a color unstyled, the same as an unset
// one; the warning says so instead of failing the load. The value is not
// echoed: it is hand-edited text bound for a terminal.
func CustomColorWarnings(custom Palette) []string {
	_, invalid := NormalizePalette(custom)
	warnings := make([]string, 0, len(invalid))
	for _, role := range invalid {
		warnings = append(warnings, "theme_"+role+" is not a hex color (#rgb or #rrggbb); that color is left unstyled")
	}
	return warnings
}
