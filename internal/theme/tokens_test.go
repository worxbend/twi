package theme

import (
	"strings"
	"testing"
)

// TestForDerivesEveryTokenFromThePalette pins the derivation contract: a
// fully populated preset produces a fully populated token set, so components
// never draw a blank cell because a derived role came up empty.
func TestForDerivesEveryTokenFromThePalette(t *testing.T) {
	for _, name := range []string{"claude", "nord", "mono", "codex"} {
		palette, ok := ResolvePalette(name, Palette{})
		if !ok {
			t.Fatalf("ResolvePalette(%q) was not found", name)
		}
		tokens := For(palette)
		for field, value := range map[string]string{
			"Canvas": tokens.Canvas, "Surface": tokens.Surface, "SurfaceHi": tokens.SurfaceHi,
			"Track": tokens.Track, "Text": tokens.Text, "Muted": tokens.Muted,
			"MutedText": tokens.MutedText, "Faint": tokens.Faint,
			"Accent": tokens.Accent, "AccentSoft": tokens.AccentSoft, "OnAccent": tokens.OnAccent,
			"Border": tokens.Border, "BorderSoft": tokens.BorderSoft,
			"Success": tokens.Success, "Warning": tokens.Warning, "Error": tokens.Error, "Info": tokens.Info,
			"OnSuccess": tokens.OnSuccess, "OnWarning": tokens.OnWarning, "OnError": tokens.OnError,
			"EmoteChip": tokens.EmoteChip, "EmoteOnChip": tokens.EmoteOnChip, "EmojiChip": tokens.EmojiChip,
			"SuccessText": tokens.SuccessText, "WarningText": tokens.WarningText,
			"Selection": tokens.Selection,
		} {
			if strings.TrimSpace(value) == "" {
				t.Errorf("For(%q).%s is empty", name, field)
			}
		}
	}
}

// TestForOnColorsAreReadable guarantees the on-color paired with each solid
// badge hue meets the same 4.5:1 text contrast the rest of the UI enforces,
// for every built-in preset.
func TestForOnColorsAreReadable(t *testing.T) {
	for _, name := range PresetNames() {
		palette, _ := ResolvePalette(name, Palette{})
		tokens := For(palette)
		pairs := map[string][2]string{
			"OnAccent":  {tokens.OnAccent, tokens.Accent},
			"OnSuccess": {tokens.OnSuccess, tokens.Success},
			"OnWarning": {tokens.OnWarning, tokens.Warning},
			"OnError":   {tokens.OnError, tokens.Error},
		}
		for field, pair := range pairs {
			foreground, foregroundOK := parseHexColor(pair[0])
			background, backgroundOK := parseHexColor(pair[1])
			if !foregroundOK || !backgroundOK {
				t.Errorf("%s %s has an unparseable pair %v", name, field, pair)
				continue
			}
			if ratio := contrastRatio(foreground, background); ratio < minimumTextContrast {
				t.Errorf("%s %s contrast = %.2f, want >= %.1f (%s on %s)", name, field, ratio, minimumTextContrast, pair[0], pair[1])
			}
		}
	}
}

// TestForDegradesInvalidHexQuietly: a custom theme with blank or malformed
// colors must still produce tokens; the derivation helpers pass broken values
// through rather than inventing colors or panicking.
func TestForDegradesInvalidHexQuietly(t *testing.T) {
	broken := Palette{Background: "not-a-color", Accent: "#9146ff"}
	tokens := For(broken)
	if tokens.Accent != "#9146ff" {
		t.Fatalf("For(broken).Accent = %q, want the valid accent passed through", tokens.Accent)
	}
	if tokens.Canvas != "not-a-color" {
		t.Fatalf("For(broken).Canvas = %q, want the broken background passed through unchanged", tokens.Canvas)
	}
	// An unreadable muted color must not be replaced when the foreground
	// itself cannot be parsed: that is a broken theme, not a low-contrast one.
	unreadable := Palette{Background: "#000000", Surface: "#000000", Foreground: "nope", Muted: "#111111"}
	if got, want := For(unreadable).MutedText, "#111111"; got != want {
		t.Fatalf("For(unreadable foreground).MutedText = %q, want %q", got, want)
	}
}

// TestMessageColors pins UI-013. EmoteChip and EmojiChip are the 0.22 washes.
// EmoteOnChip is Success walked until it clears 4.5:1 on EmoteChip. SuccessText
// and WarningText clear 4.5:1 on Background and Surface. A color that already
// clears is kept, so a passing preset does not change.
func TestMessageColors(t *testing.T) {
	for _, name := range PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := Presets()[name]
			tokens := For(palette)
			chip := Mix(palette.Surface, palette.Accent, chipBlend)
			if tokens.EmoteChip != chip {
				t.Fatalf("EmoteChip = %q, want %q", tokens.EmoteChip, chip)
			}
			emoji := Mix(palette.Surface, palette.Warning, chipBlend)
			if tokens.EmojiChip != emoji {
				t.Fatalf("EmojiChip = %q, want %q", tokens.EmojiChip, emoji)
			}
			page := []string{palette.Background, palette.Surface}
			if hexClears(palette.Success, []string{chip}, minimumTextContrast) && tokens.EmoteOnChip != palette.Success {
				t.Fatalf("EmoteOnChip = %q, want Success %q", tokens.EmoteOnChip, palette.Success)
			}
			if hexClears(palette.Success, page, minimumTextContrast) && tokens.SuccessText != palette.Success {
				t.Fatalf("SuccessText = %q, want Success %q", tokens.SuccessText, palette.Success)
			}
			if hexClears(palette.Warning, page, minimumTextContrast) && tokens.WarningText != palette.Warning {
				t.Fatalf("WarningText = %q, want Warning %q", tokens.WarningText, palette.Warning)
			}
			assertContrast(t, "EmoteOnChip/EmoteChip", tokens.EmoteOnChip, tokens.EmoteChip, minimumTextContrast)
			assertContrast(t, "SuccessText/Background", tokens.SuccessText, palette.Background, minimumTextContrast)
			assertContrast(t, "SuccessText/Surface", tokens.SuccessText, palette.Surface, minimumTextContrast)
			assertContrast(t, "WarningText/Background", tokens.WarningText, palette.Background, minimumTextContrast)
			assertContrast(t, "WarningText/Surface", tokens.WarningText, palette.Surface, minimumTextContrast)
		})
	}
}

// TestMessageColorsDegradeInvalidHex keeps a broken success or warning color
// instead of inventing one when the foreground cannot be parsed.
func TestMessageColorsDegradeInvalidHex(t *testing.T) {
	palette := Palette{
		Background: "#000000", Surface: "#000000", Foreground: "nope",
		Accent: "#225588", Warning: "#333333", Success: "#111111",
	}
	tokens := For(palette)
	if tokens.EmoteOnChip != "#111111" || tokens.SuccessText != "#111111" || tokens.WarningText != "#333333" {
		t.Fatalf("broken foreground produced EmoteOnChip %q SuccessText %q WarningText %q",
			tokens.EmoteOnChip, tokens.SuccessText, tokens.WarningText)
	}
}

func assertContrast(t *testing.T, pair, foreground, background string, floor float64) {
	t.Helper()
	if ratio := Contrast(foreground, background); ratio < floor {
		t.Errorf("%s contrast = %.2f, want >= %.1f (%s on %s)", pair, ratio, floor, foreground, background)
	}
}

// TestKindColorMapping pins which token each semantic kind resolves to, so a
// component asking for KindInfo can never silently drift off the accent hue.
func TestKindColorMapping(t *testing.T) {
	tokens := For(DefaultPalette())
	if got := tokens.Color(KindInfo); got != tokens.Accent {
		t.Fatalf("Color(KindInfo) = %q, want accent %q", got, tokens.Accent)
	}
	if got := tokens.Color(KindNeutral); got != tokens.Muted {
		t.Fatalf("Color(KindNeutral) = %q, want muted %q", got, tokens.Muted)
	}
	if got := tokens.OnColor(KindError); got != tokens.OnError {
		t.Fatalf("OnColor(KindError) = %q, want %q", got, tokens.OnError)
	}
}
