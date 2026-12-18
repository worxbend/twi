package chrome

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/termtext"
	"github.com/worxbend/twi/internal/theme"
)

func TestThousandsGroupsDigits(t *testing.T) {
	cases := map[int]string{0: "0", 7: "7", 999: "999", 1000: "1,000", 1284: "1,284", 123456: "123,456", 1234567: "1,234,567", -4321: "-4,321"}
	for n, want := range cases {
		if got := Thousands(n); got != want {
			t.Errorf("Thousands(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestElapsedRendersHoursOnlyWhenPresent(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0:00"},
		{90 * time.Second, "1:30"},
		{time.Hour + 2*time.Minute + 3*time.Second, "1:02:03"},
		{-time.Second, "0:00"},
	}
	for _, c := range cases {
		if got := Elapsed(c.d); got != c.want {
			t.Fatalf("Elapsed(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestPulse(t *testing.T) {
	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{name: "zero time reads as on", now: time.Time{}, want: true},
		{name: "even half-second", now: time.UnixMilli(0), want: true},
		{name: "odd half-second", now: time.UnixMilli(500), want: false},
		{name: "next even half-second", now: time.UnixMilli(1000), want: true},
	}
	for _, c := range cases {
		if got := Pulse(c.now); got != c.want {
			t.Fatalf("%s: Pulse(%v) = %v, want %v", c.name, c.now, got, c.want)
		}
	}
}

func TestLiveElapsedNeedsBothTimes(t *testing.T) {
	since := time.UnixMilli(1_000)
	if got := LiveElapsed(time.Time{}, since); got != 0 {
		t.Fatalf("LiveElapsed before the first tick = %v, want 0", got)
	}
	if got := LiveElapsed(since.Add(time.Minute), time.Time{}); got != 0 {
		t.Fatalf("LiveElapsed without a start = %v, want 0", got)
	}
	if got := LiveElapsed(since.Add(time.Minute), since); got != time.Minute {
		t.Fatalf("LiveElapsed = %v, want 1m", got)
	}
}

func TestGradientTextPreservesDisplayWidth(t *testing.T) {
	const label = " ✦ twi 視聴者"
	for _, phase := range []int{-7, -1, 0, 3, 8_500_000_000} {
		line := GradientText(label, Gradient{Start: "#ff8000", End: "#00c0ff", Background: "#000000", Phase: phase, Bold: true})
		if got, want := ansi.StringWidth(line), termtext.Width(label); got != want {
			t.Fatalf("gradient text width (phase=%d) = %d, want %d: %q", phase, got, want, line)
		}
		if got := ansi.Strip(line); got != label {
			t.Fatalf("gradient text (phase=%d) = %q, want %q", phase, got, label)
		}
	}
}

// TestGradientTextDrawsWhatStyledTextWould: formatting the shared background
// once changes no byte of any cell.
func TestGradientTextDrawsWhatStyledTextWould(t *testing.T) {
	const label = "─ ▤ Chat · #視聴者 "
	for _, g := range []Gradient{
		{Start: "#ff8000", End: "#00c0ff", Background: "#101010", Phase: 3, Bold: true},
		{Start: "#ff8000", End: "#00c0ff", Phase: -2},
		{Start: "#ff8000", End: "#00c0ff", Background: "#101010"},
	} {
		colors := theme.SeamlessGradient(g.Start, g.End, termtext.Width(label))
		var want strings.Builder
		cell := 0
		for cluster, width := range termtext.Clusters(label) {
			n := len(colors)
			want.WriteString(widget.StyledText(cluster, colors[((cell+g.Phase)%n+n)%n], g.Background, g.Bold))
			cell += width
		}
		if got := GradientText(label, g); got != want.String() {
			t.Fatalf("GradientText(%+v) =\n%q, want\n%q", g, got, want.String())
		}
	}
}
