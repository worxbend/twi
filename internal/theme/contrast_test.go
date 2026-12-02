package theme

import (
	"slices"
	"testing"
)

// tokenPair is one (foreground, background) pairing the UI draws today, and
// the contrast it must reach to be read.
type tokenPair struct {
	name  string
	floor float64
	roles func(p Palette, t Tokens) (foreground, background string)
}

// tokenPairs is the cross-preset contrast matrix. Text is body copy. MutedText
// is timestamp, deleted, reply, and author-meta text. HintText is status-line
// text. Faint is decoration. AccentText, ErrorText, SuccessText, and
// WarningText are page text; the solid fills stay the raw hues. EmoteOnChip
// and EmojiOnChip are chip text. SelectionText and SoftBadge are the UI-014
// pairs.
var tokenPairs = []tokenPair{
	{"Text/Canvas", minimumTextContrast, func(_ Palette, t Tokens) (string, string) { return t.Text, t.Canvas }},
	{"Text/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) { return t.Text, p.Background }},
	{"Text/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) { return t.Text, t.Surface }},
	{"MutedText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.MutedText, p.Background
	}},
	{"MutedText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.MutedText, t.Surface
	}},
	{"HintText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.HintText, t.Surface
	}},
	{"HintText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.HintText, p.Background
	}},
	{"Faint/Surface", nonTextContrast, func(_ Palette, t Tokens) (string, string) { return t.Faint, t.Surface }},
	{"AccentText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.AccentText, p.Background
	}},
	{"AccentText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.AccentText, t.Surface
	}},
	{"ErrorText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.ErrorText, p.Background
	}},
	{"ErrorText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.ErrorText, t.Surface
	}},
	{"EmoteOnChip/EmoteChip", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.EmoteOnChip, t.EmoteChip
	}},
	{"EmojiOnChip/EmojiChip", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.EmojiOnChip, t.EmojiChip
	}},
	{"SuccessText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.SuccessText, p.Background
	}},
	{"SuccessText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.SuccessText, t.Surface
	}},
	{"WarningText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.WarningText, p.Background
	}},
	{"WarningText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.WarningText, t.Surface
	}},
	{"SelectionText/Selection", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.SelectionText, t.Selection
	}},
	{"SoftBadge(Neutral)", minimumTextContrast, softBadgeRoles(KindNeutral)},
	{"SoftBadge(Accent)", minimumTextContrast, softBadgeRoles(KindAccent)},
	{"SoftBadge(Success)", minimumTextContrast, softBadgeRoles(KindSuccess)},
	{"SoftBadge(Warning)", minimumTextContrast, softBadgeRoles(KindWarning)},
	{"SoftBadge(Error)", minimumTextContrast, softBadgeRoles(KindError)},
}

func softBadgeRoles(kind Kind) func(Palette, Tokens) (string, string) {
	return func(_ Palette, t Tokens) (string, string) { return t.SoftBadge(kind) }
}

// knownLowPair lists the presets where one pair misses its floor today, and
// the review finding that owns the fix.
type knownLowPair struct {
	finding string
	presets []string
}

// knownLow is the exemption table. T-165 emptied it: every pair above clears
// its floor on every preset. An entry has to name the finding that owns the
// miss, and the matrix fails when that pair starts passing.
var knownLow = map[string]knownLowPair{}

// TestMutedTextPreservesReadableMuted pins the "passing presets keep their
// exact color" rule: a muted color that already clears 4.5:1 on both
// backgrounds is not walked toward the foreground.
func TestMutedTextPreservesReadableMuted(t *testing.T) {
	for _, name := range PresetNames() {
		palette := Presets()[name]
		if Contrast(palette.Muted, palette.Background) < minimumTextContrast ||
			Contrast(palette.Muted, palette.Surface) < minimumTextContrast {
			continue
		}
		tokens := For(palette)
		if tokens.MutedText != tokens.Muted {
			t.Errorf("%s MutedText = %q, want the already-readable Muted %q", name, tokens.MutedText, tokens.Muted)
		}
	}
}

func TestTokenPairsReadable(t *testing.T) {
	presets := Presets()
	for _, name := range PresetNames() {
		palette := presets[name]
		tokens := For(palette)
		t.Run(name, func(t *testing.T) {
			for _, pair := range tokenPairs {
				checkTokenPair(t, name, pair, palette, tokens)
			}
		})
	}
}

func checkTokenPair(t *testing.T, preset string, pair tokenPair, palette Palette, tokens Tokens) {
	t.Helper()
	foregroundHex, backgroundHex := pair.roles(palette, tokens)
	foreground, foregroundOK := parseHexColor(foregroundHex)
	background, backgroundOK := parseHexColor(backgroundHex)
	if !foregroundOK || !backgroundOK {
		t.Errorf("%s has an unparseable pair (%s on %s)", pair.name, foregroundHex, backgroundHex)
		return
	}
	ratio := contrastRatio(foreground, background)
	entry, listed := knownLow[pair.name]
	low := listed && slices.Contains(entry.presets, preset)
	switch {
	case ratio < pair.floor && !low:
		t.Errorf("%s contrast = %.2f, want >= %.1f (%s on %s)", pair.name, ratio, pair.floor, foregroundHex, backgroundHex)
	case ratio >= pair.floor && low:
		t.Errorf("%s contrast = %.2f now meets %.1f: remove %q from knownLow[%q] (%s)", pair.name, ratio, pair.floor, preset, pair.name, entry.finding)
	}
}

// TestKnownLowNamesRealPairsAndPresets keeps the exemption table honest: an
// entry with a misspelled pair or preset would never be visited, so it could
// neither fail nor go stale.
func TestKnownLowNamesRealPairsAndPresets(t *testing.T) {
	presetNames := PresetNames()
	for pairName, entry := range knownLow {
		if !slices.ContainsFunc(tokenPairs, func(pair tokenPair) bool { return pair.name == pairName }) {
			t.Errorf("knownLow names unknown pair %q", pairName)
		}
		if entry.finding == "" {
			t.Errorf("knownLow[%q] has no owning finding", pairName)
		}
		for _, preset := range entry.presets {
			if !slices.Contains(presetNames, preset) {
				t.Errorf("knownLow[%q] names unknown preset %q", pairName, preset)
			}
		}
	}
}
