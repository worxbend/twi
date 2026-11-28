package theme

import "testing"

func BenchmarkFor(b *testing.B) {
	palette := DefaultPalette()
	b.ReportAllocs()
	for b.Loop() {
		For(palette)
	}
}

func BenchmarkIdentityColor(b *testing.B) {
	palette := DefaultPalette()
	backgrounds := []string{palette.Background, palette.Surface}
	b.ReportAllocs()
	for b.Loop() {
		IdentityColor("Some_Viewer_42", backgrounds, palette.Foreground)
	}
}
