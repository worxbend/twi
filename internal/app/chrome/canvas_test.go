package chrome

import (
	"testing"

	"charm.land/lipgloss/v2"
)

func TestPaintCanvasMatchesLipgloss(t *testing.T) {
	fg, bg := "#F2EDE4", "#16121E"
	ink := NewCanvasInk(fg, bg)
	content := "abc\ndef"
	got := PaintCanvas(content, 3, 2, ink)
	want := lipgloss.NewStyle().Width(3).Height(2).Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render(content)
	if got != want {
		t.Fatalf("PaintCanvas = %q, lipgloss = %q", got, want)
	}
	short := PaintCanvas("x", 4, 1, ink)
	wantShort := lipgloss.NewStyle().Width(4).Height(1).Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render("x")
	if short != wantShort {
		t.Fatalf("short PaintCanvas = %q, lipgloss = %q", short, wantShort)
	}
	ansiShort := lipgloss.NewStyle().Foreground(lipgloss.Color("#FF0000")).Render("x")
	gotANSI := PaintCanvas(ansiShort, 4, 1, ink)
	wantANSI := lipgloss.NewStyle().Width(4).Height(1).Foreground(lipgloss.Color(fg)).Background(lipgloss.Color(bg)).Render(ansiShort)
	if gotANSI != wantANSI {
		t.Fatalf("ansi short PaintCanvas = %q, lipgloss = %q", gotANSI, wantANSI)
	}
}
