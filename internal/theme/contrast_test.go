package theme

import (
	"slices"
	"testing"
)

// nonTextContrast is the WCAG 1.4.11 bar for decoration a reader still has to
// make out (separators, track glyphs), as opposed to text.
const nonTextContrast = 3.0

// tokenPair is one (foreground, background) pairing the UI draws today, and
// the contrast it must reach to be read.
type tokenPair struct {
	name  string
	floor float64
	roles func(p Palette, t Tokens) (foreground, background string)
}

// tokenPairs is the cross-preset contrast matrix. MutedText is timestamp,
// deleted, reply, and author-meta text. EmoteOnChip, SuccessText, and
// WarningText are the UI-013 message colors. The other pairs still name the
// colors drawn at b7702a9.
var tokenPairs = []tokenPair{
	{"Text/Canvas", minimumTextContrast, func(_ Palette, t Tokens) (string, string) { return t.Text, t.Canvas }},
	{"MutedText/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) {
		return t.MutedText, p.Background
	}},
	{"MutedText/Surface", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.MutedText, t.Surface
	}},
	{"Faint/Surface", nonTextContrast, func(_ Palette, t Tokens) (string, string) { return t.Faint, t.Surface }},
	{"Success/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) { return t.Success, p.Background }},
	{"Warning/Background", minimumTextContrast, func(p Palette, t Tokens) (string, string) { return t.Warning, p.Background }},
	{"EmoteOnChip/EmoteChip", minimumTextContrast, func(_ Palette, t Tokens) (string, string) {
		return t.EmoteOnChip, t.EmoteChip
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
	{"Text/Selection", minimumTextContrast, func(_ Palette, t Tokens) (string, string) { return t.Text, t.Selection }},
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

// knownLow records every preset pair below its floor at b7702a9. It only
// shrinks: a pair that starts passing fails the matrix until its entry is
// removed, and T-165 empties the table.
var knownLow = map[string]knownLowPair{
	// Darkening a light background toward the canvas pulls it toward the
	// dark body text. No review finding covers this pair yet.
	"Text/Canvas": {finding: "unfiled (found by T-009)", presets: []string{
		"solarized-light",
	}},
	"Faint/Surface": {finding: "UI-012", presets: []string{
		"abyss", "amber-crt", "arctic-neon", "ayu-dark", "ayu-mirage", "blood-moon",
		"btop", "bullion", "carbon", "catppuccin-frappe", "catppuccin-latte",
		"catppuccin-macchiato", "catppuccin-mocha", "claude", "cobalt2", "codex",
		"cyberpunk", "deep-ocean", "dracula", "emerald-noir", "everforest",
		"github-light", "gruvbox", "gruvbox-light", "horizon", "hotline", "kanagawa",
		"magma", "matrix", "midnight-ember", "mint-noir", "mono", "monokai",
		"neon-tokyo", "night-owl", "nightfox", "nord", "obsidian", "oceanic-next",
		"one-dark", "orchid", "palenight", "plasma", "rose-pine", "rose-pine-dawn",
		"rose-pine-moon", "ruby", "sapphire", "solarized-dark", "solarized-light",
		"spectre", "synthwave-84", "tokyo-night", "toxic", "ultraviolet", "vaporwave",
		"zenburn",
	}},
	"Success/Background": {finding: "UI-013", presets: []string{
		"catppuccin-latte", "gruvbox-light", "rose-pine", "rose-pine-moon",
		"solarized-light", "zenburn",
	}},
	"Warning/Background": {finding: "UI-013", presets: []string{
		"catppuccin-latte", "gruvbox-light", "rose-pine-dawn", "solarized-light",
	}},
	"Text/Selection": {finding: "UI-014", presets: []string{
		"catppuccin-frappe", "everforest", "one-dark", "palenight", "solarized-dark",
		"solarized-light", "zenburn",
	}},
	"SoftBadge(Neutral)": {finding: "UI-014", presets: []string{
		"abyss", "amber-crt", "arctic-neon", "ayu-dark", "ayu-mirage", "blood-moon",
		"btop", "bullion", "catppuccin-frappe", "catppuccin-latte",
		"catppuccin-macchiato", "catppuccin-mocha", "claude", "cobalt2", "codex",
		"cyberpunk", "deep-ocean", "dracula", "emerald-noir", "everforest", "gruvbox",
		"gruvbox-light", "horizon", "hotline", "kanagawa", "magma", "matrix",
		"midnight-ember", "mono", "monokai", "neon-tokyo", "night-owl", "nightfox",
		"nord", "obsidian", "oceanic-next", "one-dark", "orchid", "palenight", "plasma",
		"rose-pine", "rose-pine-dawn", "rose-pine-moon", "ruby", "sapphire",
		"solarized-dark", "solarized-light", "spectre", "synthwave-84", "tokyo-night",
		"ultraviolet", "vaporwave", "zenburn",
	}},
	"SoftBadge(Accent)": {finding: "UI-014", presets: []string{
		"catppuccin-frappe", "catppuccin-latte", "catppuccin-macchiato",
		"catppuccin-mocha", "claude", "dracula", "everforest", "github-light",
		"gruvbox", "gruvbox-light", "horizon", "kanagawa", "monokai", "nightfox",
		"nord", "oceanic-next", "palenight", "plasma", "rose-pine-dawn", "ruby",
		"sapphire", "solarized-dark", "solarized-light", "tokyo-night", "ultraviolet",
		"zenburn",
	}},
	"SoftBadge(Success)": {finding: "UI-014", presets: []string{
		"catppuccin-frappe", "catppuccin-latte", "cobalt2", "everforest",
		"github-light", "gruvbox", "gruvbox-light", "nightfox", "nord", "oceanic-next",
		"rose-pine", "rose-pine-moon", "solarized-dark", "solarized-light", "zenburn",
	}},
	"SoftBadge(Warning)": {finding: "UI-014", presets: []string{
		"catppuccin-frappe", "catppuccin-latte", "cobalt2", "everforest",
		"github-light", "gruvbox-light", "nord", "rose-pine-dawn", "solarized-dark",
		"solarized-light", "zenburn",
	}},
	"SoftBadge(Error)": {finding: "UI-014", presets: []string{
		"ayu-dark", "ayu-mirage", "btop", "catppuccin-frappe", "catppuccin-latte",
		"catppuccin-macchiato", "catppuccin-mocha", "claude", "cobalt2", "codex",
		"cyberpunk", "dracula", "everforest", "github-light", "gruvbox", "horizon",
		"kanagawa", "monokai", "night-owl", "nightfox", "nord", "oceanic-next",
		"one-dark", "palenight", "rose-pine", "rose-pine-dawn", "rose-pine-moon",
		"solarized-dark", "solarized-light", "synthwave-84", "tokyo-night", "zenburn",
	}},
}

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
