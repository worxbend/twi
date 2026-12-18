package app

import (
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/render"
	"github.com/worxbend/twi/internal/theme"
)

func TestGradientForegroundTextPreservesDisplayWidth(t *testing.T) {
	const label = " ✦ twi 視聴者"
	for _, phase := range []int{-7, -1, 0, 3} {
		line := gradientForegroundText(label, gradientStyle{
			start: "#ff8000", end: "#00c0ff", background: "#000000", phase: phase, bold: true,
		})
		if got, want := lipgloss.Width(line), lipgloss.Width(label); got != want {
			t.Fatalf("gradient text width (phase=%d) = %d, want %d: %q", phase, got, want, line)
		}
		if got := ansi.Strip(line); got != label {
			t.Fatalf("gradient text (phase=%d) = %q, want %q", phase, got, label)
		}
	}
}

func TestGradientPhaseNormalizesNegativeTimestamps(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.frames.lastFrameAt = time.UnixMilli(-5000)
	phase := gradientPhase(model, 12)
	if phase < 0 || phase >= 12 {
		t.Fatalf("gradientPhase(negative timestamp) = %d, want in [0, 12)", phase)
	}
}

func TestGradientEndpointStaysDistinctForColorPresets(t *testing.T) {
	for _, name := range []string{"codex", "btop"} {
		palette, ok := theme.ResolvePalette(name, theme.Palette{})
		if !ok {
			t.Fatalf("theme.ResolvePalette(%q) was not found", name)
		}
		model := newTestShellModel()
		setTheme(&model, palette)
		if strings.EqualFold(model.theme.Accent, gradientEndColor(model)) {
			t.Fatalf("%s gradient endpoint = accent %q, want a distinct theme color", name, model.theme.Accent)
		}
	}

	mono, ok := theme.ResolvePalette("mono", theme.Palette{})
	if !ok {
		t.Fatal("theme.ResolvePalette(\"mono\") was not found")
	}
	model := newTestShellModel()
	setTheme(&model, mono)
	if !strings.EqualFold(model.theme.Accent, gradientEndColor(model)) {
		t.Fatalf("mono gradient endpoint = %q, want solid accent %q", gradientEndColor(model), model.theme.Accent)
	}
}

func TestSplashViewHasAnimatedLogoAndNamedBootPhases(t *testing.T) {
	cfg := config.Default()
	model := newMockModel("alpha", cfg)
	model.width, model.height = 88, 22
	started := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	model.frames.splashUntil = started.Add(widget.SplashDuration)

	loading := ansi.Strip(splashViewAt(model, started))
	if !strings.Contains(loading, "████████") || !strings.Contains(loading, "twi · loading palette") {
		t.Fatalf("initial splash missing logo or loading phase:\n%s", loading)
	}
	// Expressed as a share of widget.SplashDuration rather than a fixed number of
	// milliseconds, so changing the splash length does not silently move
	// this assertion into a different phase.
	ready := ansi.Strip(splashViewAt(model, started.Add(widget.SplashDuration*9/10)))
	if !strings.Contains(ready, "ready for #alpha") || !strings.Contains(ready, "█") {
		t.Fatalf("late splash missing ready phase or progress:\n%s", ready)
	}
	if loading == ready {
		t.Fatal("splash frames are identical across animation phases")
	}
}

func TestSplashViewRemainsResponsiveOnCompactTerminal(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 30, 8
	now := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	model.frames.splashUntil = now.Add(widget.SplashDuration)

	view := splashViewAt(model, now.Add(time.Second))
	assertViewFits(t, view, 30, 8)
}

func TestSplashViewFitsVeryShortTerminals(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	now := time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)
	model.frames.splashUntil = now.Add(widget.SplashDuration)

	for _, height := range []int{1, 3, 5} {
		model.width, model.height = 30, height
		view := splashViewAt(model, now.Add(time.Second))
		assertViewFits(t, view, model.width, height)
	}
}

func TestChatRowsUseMessageRailsMailIconsAndEmoji(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 88, 22
	rows := ansi.Strip(strings.Join(chatRows(model, model.layout()), "\n"))
	for _, want := range []string{"│ ✉ ", "✨", "💜", "👀", "🔔"} {
		if !strings.Contains(rows, want) {
			t.Fatalf("decorated chat rows missing %q:\n%s", want, rows)
		}
	}
}

func TestAnimatingMessageRailChangesWithSharedFrame(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	block := chatRowBlock{animating: true}
	row := render.Row{Fragments: []render.Fragment{{Kind: render.FragmentText, Text: "hello"}}}
	paint := func() string {
		colors := paintBlock(model, block, 0, gradientPhase(model, railGradientSteps))
		return messageRowColored(block, 0, row, 40, colors)
	}
	model.frames.lastFrameAt = time.UnixMilli(1600)
	first := paint()
	model.frames.lastFrameAt = time.UnixMilli(1800)
	second := paint()
	if first == second {
		t.Fatal("animated message rail did not change with the shared frame clock")
	}
	if !strings.Contains(first, "✉") || !strings.Contains(second, "✉") {
		t.Fatal("animated message rail dropped the mail icon")
	}
}

func TestMockEmotePickerIncludesExpandedEmojiSet(t *testing.T) {
	entries := sampleEmoteEntries()
	names := make(map[string]bool, len(entries))
	for _, entry := range entries {
		names[entry.Name] = true
	}
	for _, want := range []string{"✨", "💜", "🔥", "😂", "🎉", "👀", "🚀", "💬", "🌈", "⚡"} {
		if !names[want] {
			t.Fatalf("emote picker entries missing emoji %q", want)
		}
	}
}
