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
			"MutedText": tokens.MutedText, "HintText": tokens.HintText, "Faint": tokens.Faint,
			"AccentText": tokens.AccentText, "ErrorText": tokens.ErrorText,
			"Accent": tokens.Accent, "AccentSoft": tokens.AccentSoft, "OnAccent": tokens.OnAccent,
			"Border": tokens.Border, "BorderSoft": tokens.BorderSoft,
			"Success": tokens.Success, "Warning": tokens.Warning, "Error": tokens.Error, "Info": tokens.Info,
			"OnSuccess": tokens.OnSuccess, "OnWarning": tokens.OnWarning, "OnError": tokens.OnError,
			"EmoteChip": tokens.EmoteChip, "EmoteOnChip": tokens.EmoteOnChip,
			"SuccessText": tokens.SuccessText, "WarningText": tokens.WarningText,
			"Selection": tokens.Selection, "SelectionText": tokens.SelectionText,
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
			"OnAccent":      {tokens.OnAccent, tokens.Accent},
			"OnSuccess":     {tokens.OnSuccess, tokens.Success},
			"OnWarning":     {tokens.OnWarning, tokens.Warning},
			"OnError":       {tokens.OnError, tokens.Error},
			"OnNeutral":     {tokens.OnColor(KindNeutral), tokens.Color(KindNeutral)},
			"SelectionText": {tokens.SelectionText, tokens.Selection},
		}
		for _, kind := range []Kind{KindNeutral, KindAccent, KindSuccess, KindWarning, KindError, KindInfo} {
			foreground, background := tokens.SoftBadge(kind)
			pairs["SoftBadge("+kindLabel(kind)+")"] = [2]string{foreground, background}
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
	brokenTokens := For(unreadable)
	if got, want := brokenTokens.MutedText, "#111111"; got != want {
		t.Fatalf("For(unreadable foreground).MutedText = %q, want %q", got, want)
	}
	if got, want := brokenTokens.HintText, "#111111"; got != want {
		t.Fatalf("For(unreadable foreground).HintText = %q, want %q", got, want)
	}
}

// TestHintTextClearsTextContrast pins UI-012: status-line text is
// readableTint(Muted, Foreground, {Surface, Background}, 4.5). When that
// tint already clears, the token keeps it. When the foreground itself misses
// the bar, the token still has to clear 4.5:1 on both backgrounds.
func TestHintTextClearsTextContrast(t *testing.T) {
	for _, name := range PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := Presets()[name]
			tokens := For(palette)
			backgrounds := []string{palette.Surface, palette.Background}
			formula := readableTint(palette.Muted, palette.Foreground, backgrounds, minimumTextContrast)
			if hexClears(formula, backgrounds, minimumTextContrast) && tokens.HintText != formula {
				t.Fatalf("HintText = %q, want readableTint %q", tokens.HintText, formula)
			}
			assertContrast(t, "HintText/Surface", tokens.HintText, palette.Surface, minimumTextContrast)
			assertContrast(t, "HintText/Background", tokens.HintText, palette.Background, minimumTextContrast)
		})
	}
}

// TestFaintClearsNonTextContrastOnSurface pins the decoration floor. Faint
// starts at the muted color mixed toward the background, then walks toward
// the foreground until separators clear 3:1 on Surface.
func TestFaintClearsNonTextContrastOnSurface(t *testing.T) {
	for _, name := range PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := Presets()[name]
			tokens := For(palette)
			want := readableTint(Mix(palette.Muted, palette.Background, 0.45), palette.Foreground, []string{palette.Surface}, nonTextContrast)
			if tokens.Faint != want {
				t.Fatalf("Faint = %q, want %q", tokens.Faint, want)
			}
			assertContrast(t, "Faint/Surface", tokens.Faint, palette.Surface, nonTextContrast)
		})
	}
}

// TestBorderClearsFrameContrastOnCanvas pins the frame ink. Every preset's
// Border clears frameContrast on the canvas frames are drawn on; a preset
// whose border already clears keeps its exact color, and the light presets
// whose border sat on the darkened canvas (GitHub Light about 1.05:1,
// Catppuccin Latte 1.01:1) do not keep theirs.
func TestBorderClearsFrameContrastOnCanvas(t *testing.T) {
	moved := map[string]bool{}
	for _, name := range PresetNames() {
		palette := Presets()[name]
		tokens := For(palette)
		assertContrast(t, name+" Border/Canvas", tokens.Border, tokens.Canvas, frameContrast)
		if Contrast(palette.Border, tokens.Canvas) >= frameContrast && tokens.Border != palette.Border {
			t.Errorf("%s Border = %q, want the passing palette border %q", name, tokens.Border, palette.Border)
		}
		moved[name] = tokens.Border != palette.Border
	}
	for _, name := range []string{"github-light", "catppuccin-latte", "gruvbox-light", "rose-pine-dawn"} {
		if !moved[name] {
			t.Errorf("%s kept its palette border, which misses %.2f:1 on the canvas", name, frameContrast)
		}
	}
	if got := For(Palette{Border: "nope", Background: "#ffffff", Foreground: "#000000"}).Border; got != "nope" {
		t.Errorf("For(unparseable border).Border = %q, want it passed through", got)
	}
}

// TestBodyTextKeepsAPassingForeground pins the exact-color rule for body
// copy and the canvas. A foreground that already clears the eased canvas,
// the background, and the surface is not replaced. A canvas that already
// clears stays at the full darkening.
func TestBodyTextKeepsAPassingForeground(t *testing.T) {
	for _, name := range PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := Presets()[name]
			tokens := For(palette)
			darkened := Darken(palette.Background, canvasDarken)
			if Contrast(palette.Foreground, darkened) >= minimumTextContrast && tokens.Canvas != darkened {
				t.Fatalf("Canvas = %q, want the full darkening %q", tokens.Canvas, darkened)
			}
			against := []string{tokens.Canvas, palette.Background, palette.Surface}
			if hexClears(palette.Foreground, against, minimumTextContrast) && tokens.Text != palette.Foreground {
				t.Fatalf("Text = %q, want foreground %q", tokens.Text, palette.Foreground)
			}
			assertContrast(t, "Text/Canvas", tokens.Text, tokens.Canvas, minimumTextContrast)
			assertContrast(t, "Text/Background", tokens.Text, palette.Background, minimumTextContrast)
			assertContrast(t, "Text/Surface", tokens.Text, palette.Surface, minimumTextContrast)
		})
	}
}

// TestMessageColors pins UI-013. EmoteChip is the 0.22 wash.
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
			if tokens.Success != palette.Success || tokens.Warning != palette.Warning {
				t.Fatalf("Success %q Warning %q, want the raw hues %q and %q",
					tokens.Success, tokens.Warning, palette.Success, palette.Warning)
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

func kindLabel(kind Kind) string {
	switch kind {
	case KindNeutral:
		return "Neutral"
	case KindAccent:
		return "Accent"
	case KindSuccess:
		return "Success"
	case KindWarning:
		return "Warning"
	case KindError:
		return "Error"
	case KindInfo:
		return "Info"
	default:
		return "unknown"
	}
}

// TestSoftBadgeKeepsAReadableHue pins UI-014: the quiet badge keeps its hue
// when that hue already clears 4.5:1 on the 0.18 surface wash, and otherwise
// walks toward body text. The pair still has to clear when body text itself
// misses the bar.
func TestSoftBadgeKeepsAReadableHue(t *testing.T) {
	for _, name := range PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := Presets()[name]
			tokens := For(palette)
			for _, kind := range []Kind{KindNeutral, KindAccent, KindSuccess, KindWarning, KindError, KindInfo} {
				hue := tokens.Color(kind)
				background := Mix(palette.Surface, hue, softBadgeBlend)
				gotForeground, gotBackground := tokens.SoftBadge(kind)
				if gotBackground != background {
					t.Fatalf("SoftBadge(%s) background = %q, want %q", kindLabel(kind), gotBackground, background)
				}
				want := readableTint(hue, tokens.Text, []string{background}, minimumTextContrast)
				if hexClears(want, []string{background}, minimumTextContrast) && gotForeground != want {
					t.Fatalf("SoftBadge(%s) foreground = %q, want %q", kindLabel(kind), gotForeground, want)
				}
				assertContrast(t, "SoftBadge("+kindLabel(kind)+")", gotForeground, gotBackground, minimumTextContrast)
			}
		})
	}
}

// TestSelectionTextClearsTextContrast pins UI-014: selected-row text is
// readableTint(Foreground, black-or-white, {Selection}, 4.5). A foreground
// that already clears is kept.
func TestSelectionTextClearsTextContrast(t *testing.T) {
	for _, name := range PresetNames() {
		t.Run(name, func(t *testing.T) {
			palette := Presets()[name]
			tokens := For(palette)
			selection := []string{tokens.Selection}
			formula := readableTint(palette.Foreground, contrastPole(selection), selection, minimumTextContrast)
			if hexClears(formula, selection, minimumTextContrast) && tokens.SelectionText != formula {
				t.Fatalf("SelectionText = %q, want %q", tokens.SelectionText, formula)
			}
			assertContrast(t, "SelectionText/Selection", tokens.SelectionText, tokens.Selection, minimumTextContrast)
		})
	}
}

// TestAccentWashAndOnAccentAreShared pins the single derivation: AccentSoft
// and Selection are one wash, and OnInfo is OnAccent.
func TestAccentWashAndOnAccentAreShared(t *testing.T) {
	for _, name := range PresetNames() {
		palette := Presets()[name]
		tokens := For(palette)
		wash := Mix(palette.Surface, palette.Accent, 0.25)
		if tokens.AccentSoft != wash || tokens.Selection != wash {
			t.Fatalf("%s AccentSoft %q Selection %q, want %q", name, tokens.AccentSoft, tokens.Selection, wash)
		}
		if tokens.OnInfo != tokens.OnAccent {
			t.Fatalf("%s OnInfo = %q, want OnAccent %q", name, tokens.OnInfo, tokens.OnAccent)
		}
	}
}

// TestSoftBadgeDegradesInvalidHex keeps a broken hue instead of panicking
// or inventing a color when the surface cannot be parsed.
func TestSoftBadgeDegradesInvalidHex(t *testing.T) {
	tokens := For(Palette{Surface: "nope", Foreground: "nope", Muted: "nope"})
	foreground, background := tokens.SoftBadge(KindNeutral)
	if foreground != "nope" || background != "nope" {
		t.Fatalf("SoftBadge = %q on %q, want the broken hue on the broken surface", foreground, background)
	}
	if got := tokens.SelectionText; got != "nope" {
		t.Fatalf("SelectionText = %q, want the broken foreground", got)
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
