package theme

import (
	"slices"
	"testing"
)

func TestNamesListsThePresetsThenCustom(t *testing.T) {
	want := append(PresetNames(), ThemeCustom)
	if got := Names(); !slices.Equal(got, want) {
		t.Fatalf("Names() = %q, want %q", got, want)
	}
}

func TestResolveFallsBackToTheDefaultPalette(t *testing.T) {
	if got := Resolve("no-such-theme", Palette{}); got != DefaultPalette() {
		t.Fatalf("Resolve(unknown) = %+v, want DefaultPalette()", got)
	}
	if got := Resolve(" Nord ", Palette{}); got != Presets()["nord"] {
		t.Fatalf("Resolve(\" Nord \") = %+v, want the nord preset", got)
	}
}

func TestResolveNormalizesTheCustomPalette(t *testing.T) {
	got := Resolve(ThemeCustom, Palette{Accent: "fff", Muted: "blue"})
	if got.Accent != "#ffffff" || got.Muted != "" {
		t.Fatalf("Resolve(custom) accent, muted = %q, %q; want %q, %q", got.Accent, got.Muted, "#ffffff", "")
	}
}

func TestCustomColorWarningsNamesEachInvalidRoleInFieldOrder(t *testing.T) {
	got := CustomColorWarnings(Palette{Border: "\x1b[31m", Accent: "#abc", Muted: "blue"})
	want := []string{
		"theme_muted is not a hex color (#rgb or #rrggbb); that color is left unstyled",
		"theme_border is not a hex color (#rgb or #rrggbb); that color is left unstyled",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("CustomColorWarnings() = %q, want %q", got, want)
	}
}
