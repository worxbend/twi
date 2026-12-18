package termtext

import (
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// The shared fixtures every cut is checked against. Zero-width joiners are
// escaped so the bytes under test stay visible in review.
const (
	family   = "\U0001F468\u200d\U0001F469\u200d\U0001F467" // one cluster, 2 cells
	flag     = "\U0001F1EF\U0001F1F5"                       // one cluster, 2 cells
	eAcute   = "e\u0301"                                    // one cluster, 1 cell
	cjk      = "日本語"                                        // three clusters, 6 cells
	keycap   = "1\uFE0F\u20E3"                              // one cluster, 2 cells
	mixedRow = "a" + family + flag + eAcute + "日"
)

func TestWidthCountsTerminalCells(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"empty", "", 0},
		{"ascii", "hello", 5},
		{"cjk is double width", cjk, 6},
		{"zwj family is one wide cluster", family, 2},
		{"flag is one wide cluster", flag, 2},
		{"combining mark adds no cell", eAcute, 1},
		{"mixed row", mixedRow, 8},
		{"esc adds no cell and what follows it prints", "a\x1b[2Jb", 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Width(tc.in); got != tc.want {
				t.Fatalf("Width(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

type cutCase struct {
	name  string
	in    string
	cells int
	want  string
}

func runCutCases(t *testing.T, fn string, cut func(string, int) string, cases []cutCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cut(tc.in, tc.cells); got != tc.want {
				t.Fatalf("%s(%q, %d) = %q, want %q", fn, tc.in, tc.cells, got, tc.want)
			}
		})
	}
}

func TestTakeKeepsWholeClustersThatFit(t *testing.T) {
	runCutCases(t, "Take", Take, []cutCase{
		{"ascii prefix", "hello", 3, "hel"},
		{"whole string fits", "hi", 10, "hi"},
		{"zero limit", "hello", 0, ""},
		{"negative limit", "hello", -1, ""},
		{"empty input", "", 4, ""},
		{"wide cluster at boundary is dropped", cjk, 3, "日"},
		{"cjk on a cluster boundary", cjk, 4, "日本"},
		{"zwj family is not split", "a" + family + "b", 2, "a"},
		{"zwj family kept when it fits", "a" + family + "b", 3, "a" + family},
		{"flag is not split", flag + flag, 3, flag},
		{"combining mark stays with its base", eAcute + eAcute, 1, eAcute},
		{"width one cannot hold a wide glyph", "日", 1, ""},
		{"keycap is two cells", keycap + "x", 2, keycap},
		{"keycap is not half drawn", "x" + keycap, 2, "x"},
	})
}

func TestTakeWithWidthReportsThePrefixCells(t *testing.T) {
	for _, in := range []string{"", "hello", cjk, "a" + family + "b", flag + flag, eAcute + eAcute, mixedRow} {
		for cells := -1; cells <= Width(in)+1; cells++ {
			prefix, used := TakeWithWidth(in, cells)
			if want := Take(in, cells); prefix != want || used != Width(want) {
				t.Fatalf("TakeWithWidth(%q, %d) = (%q, %d), want (%q, %d)", in, cells, prefix, used, want, Width(want))
			}
		}
	}
}

func TestTakeTailKeepsWholeClustersFromTheEnd(t *testing.T) {
	runCutCases(t, "TakeTail", TakeTail, []cutCase{
		{"ascii suffix", "0123456789tail", 4, "tail"},
		{"whole string fits", "hi", 10, "hi"},
		{"zero limit", "hello", 0, ""},
		{"negative limit", "hello", -1, ""},
		{"empty input", "", 4, ""},
		{"wide cluster at boundary is dropped", cjk, 3, "語"},
		{"zwj family is not split", "prefix " + family, 2, family},
		{"flag is not split", "x" + flag, 1, ""},
		{"combining mark stays with its base", "x" + eAcute, 1, eAcute},
		{"width one cannot hold a wide glyph", "ab日", 1, ""},
	})
}

func TestFitPadsOrCutsWithoutEllipsis(t *testing.T) {
	runCutCases(t, "Fit", Fit, []cutCase{
		{"cut", "hello", 3, "hel"},
		{"pad", "hi", 4, "hi  "},
		{"exact", "hello", 5, "hello"},
		{"empty pads to width", "", 2, "  "},
		{"zero width", "hello", 0, ""},
		{"negative width", "hello", -2, ""},
		{"dropped wide cluster leaves a pad cell", "日本", 3, "日 "},
		{"width one with a wide glyph", "日", 1, " "},
		{"zwj family pads after the cluster", family, 3, family + " "},
		{"keycap pads after two cells", keycap, 3, keycap + " "},
	})
}

func TestTruncateEndsWithEllipsisWhenThereIsRoom(t *testing.T) {
	runCutCases(t, "Truncate", Truncate, []cutCase{
		{"fits unchanged", "hello", 5, "hello"},
		{"ellipsis", "hello world", 8, "hello..."},
		{"too narrow for an ellipsis", "hello", 3, "hel"},
		{"zero limit", "hello", 0, ""},
		{"wide cluster before the ellipsis is dropped", cjk + cjk, 5, "日..."},
		{"flag before the ellipsis is dropped", flag + flag + flag, 4, "..."},
	})
}

func TestFitEllipsisPadsOrTruncates(t *testing.T) {
	runCutCases(t, "FitEllipsis", FitEllipsis, []cutCase{
		{"pad", "hi", 4, "hi  "},
		{"ellipsis", "hello world", 8, "hello..."},
		{"exact", "hello", 5, "hello"},
		{"zero width", "hello", 0, ""},
		{"wide cluster dropped then padded", cjk + cjk, 4, "... "},
		{"too narrow for an ellipsis pads the gap", cjk, 3, "日 "},
	})
}

func TestTruncateToFractionCountsClusters(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		fraction float64
		want     string
	}{
		{"half", "abcd", 0.5, "ab"},
		{"all", "abcd", 1, "abcd"},
		{"none", "abcd", 0, ""},
		{"below zero clamps", "abcd", -1, ""},
		{"above one clamps", "abcd", 2, "abcd"},
		{"nan clamps to empty", "abcd", math.NaN(), ""},
		{"negative inf clamps to empty", "abcd", math.Inf(-1), ""},
		{"positive inf clamps to all", "abcd", math.Inf(1), "abcd"},
		{"empty input", "", 0.5, ""},
		{"rounds down", "abc", 0.5, "a"},
		{"zwj family counts once", family + "x", 0.5, family},
		{"combining mark counts once", eAcute + eAcute, 0.5, eAcute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TruncateToFraction(tc.in, tc.fraction); got != tc.want {
				t.Fatalf("TruncateToFraction(%q, %v) = %q, want %q", tc.in, tc.fraction, got, tc.want)
			}
		})
	}
}

func TestWrapIndentedBreaksBetweenWords(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		width int
		want  []string
	}{
		{"fits on one line", "alpha beta", 20, []string{" alpha beta"}},
		{"breaks before the overflowing word", "alpha beta gamma", 12, []string{" alpha beta", " gamma"}},
		{"collapses whitespace", "  alpha \n beta  ", 20, []string{" alpha beta"}},
		{"long word is not split", "supercalifragilistic", 5, []string{" supercalifragilistic"}},
		{"empty text is one empty line", "", 10, []string{""}},
		{"blank text is one empty line", " \t ", 10, []string{""}},
		{"zero width wraps every word", "a b", 0, []string{" a", " b"}},
		{"counts wide cells", "日本 語", 5, []string{" 日本", " 語"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WrapIndented(tc.in, " ", tc.width); !slices.Equal(got, tc.want) {
				t.Fatalf("WrapIndented(%q, %q, %d) = %q, want %q", tc.in, " ", tc.width, got, tc.want)
			}
		})
	}
}

func TestWrapIndentedReservesTheIndentWidth(t *testing.T) {
	got := WrapIndented("ab cd", "--", 6)
	want := []string{"--ab", "--cd"}
	if !slices.Equal(got, want) {
		t.Fatalf("WrapIndented = %q, want %q", got, want)
	}
}

type clusterCell struct {
	text  string
	width int
}

func collectClusters(s string) []clusterCell {
	var out []clusterCell
	for cluster, width := range Clusters(s) {
		out = append(out, clusterCell{cluster, width})
	}
	return out
}

func TestClustersYieldsEachClusterWithItsWidth(t *testing.T) {
	want := []clusterCell{{"a", 1}, {family, 2}, {flag, 2}, {eAcute, 1}, {"日", 2}}
	if got := collectClusters(mixedRow); !slices.Equal(got, want) {
		t.Fatalf("Clusters(%q) = %+v, want %+v", mixedRow, got, want)
	}
	if got := collectClusters(""); len(got) != 0 {
		t.Fatalf("Clusters(\"\") yielded %+v, want nothing", got)
	}
}

func TestClustersStopsWhenTheLoopBreaks(t *testing.T) {
	var seen []string
	for cluster := range Clusters("abc") {
		seen = append(seen, cluster)
		if cluster == "b" {
			break
		}
	}
	if want := []string{"a", "b"}; !slices.Equal(seen, want) {
		t.Fatalf("Clusters stopped after %q, want %q", seen, want)
	}
}

// agreeWithAnsi fails unless plain text s measures the same by Width and by
// x/ansi's StringWidth, and its clusters agree with both. It is the
// contract that lets a row cut here sit in a lipgloss frame.
func agreeWithAnsi(t *testing.T, s string) {
	t.Helper()
	if got, want := Width(s), ansi.StringWidth(s); got != want {
		t.Fatalf("Width(%q) = %d, ansi.StringWidth = %d", s, got, want)
	}
	clustersAgree(t, s)
}

// clustersAgree fails unless the cells Clusters yields add up to Width(s)
// and the clusters joined back together are s. It holds for any bytes.
func clustersAgree(t *testing.T, s string) {
	t.Helper()
	joined, sum := joinClusters(s)
	if width := Width(s); sum != width {
		t.Fatalf("cluster widths of %q sum to %d, Width = %d", s, sum, width)
	}
	if joined != s {
		t.Fatalf("Clusters(%q) joined = %q", s, joined)
	}
}

// joinClusters puts the clusters of s back together and adds up their cells.
func joinClusters(s string) (joined string, cells int) {
	var builder strings.Builder
	for cluster, width := range Clusters(s) {
		builder.WriteString(cluster)
		cells += width
	}
	return builder.String(), cells
}

// plainText is s as termtext expects it: valid UTF-8 without ESC, which
// would start an escape sequence that ansi.StringWidth skips.
func plainText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x1b", "")
}

// TestWidthAgreesWithAnsi covers the text rivo/uniseg measured differently
// from x/ansi (keycaps, VS16 after a text character, U+2630, U+2E3B, U+0600)
// next to the text both always agreed on. The wants are x/ansi's widths.
func TestWidthAgreesWithAnsi(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"ascii", "hello", 5},
		{"cjk", cjk, 6},
		{"zwj family", family, 2},
		{"flag", flag, 2},
		{"skin tone", "\U0001F44D\U0001F3FD", 2},
		{"keycap", keycap, 2},
		{"text character with VS16", "a\uFE0F", 2},
		{"U+2630 trigram for heaven", "\u2630", 2},
		{"U+2E3B three-em dash", "\u2E3B", 1},
		{"U+0600 arabic number sign", "\u0600", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agreeWithAnsi(t, tc.in)
			if got := Width(tc.in); got != tc.want {
				t.Fatalf("Width(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

// TestWidthCountsPrintableASCIIRunsAsClusters pins the shortcut Width takes
// over printable ASCII to the clusters it skips: every pair of printable
// bytes, then each byte before text that can join it (a combining accent, a
// variation selector, a keycap, ZWJ), wide text, controls, and invalid bytes.
func TestWidthCountsPrintableASCIIRunsAsClusters(t *testing.T) {
	tails := []string{"", "x", "\u0301", "\uFE0F", "\uFE0F\u20E3", "\u200d", "\u200d" + family, cjk, family, flag, "\r\n", "\t", "\x1b[1m", "\x7f", "\xff", "\u0600x"}
	for a := byte(' '); a <= '~'; a++ {
		for b := byte(' '); b <= '~'; b++ {
			clustersAgree(t, string([]byte{a, b}))
		}
		for _, tail := range tails {
			clustersAgree(t, string(a)+tail)
			clustersAgree(t, "ab"+string(a)+tail+"cd")
			clustersAgree(t, tail+string(a)+"z")
		}
	}
}

// TestClustersAgreeWithAnsiAcrossScalars walks Unicode scalar values in
// contexts that exercise the stateful segmentation rules (combining marks,
// ZWJ sequences, regional indicator pairs, emoji modifiers, Hangul). It
// visits every value in the blocks those rules mostly draw on and samples
// the rest.
func TestClustersAgreeWithAnsiAcrossScalars(t *testing.T) {
	contexts := [][2]string{
		{"a", "\u0301b"},
		{"\U0001F468\u200d", "\u200d\U0001F467"},
		{"\U0001F1EF", "\U0001F1F5"},
		{"\u1100", "\U0001F3FB\ufe0f"},
	}
	ranges := []struct{ lo, hi, step rune }{
		{0, 0x3000, 1},
		{0x3000, 0x1F000, 61},
		{0x1F000, 0x1FB00, 1},
		{0x1FB00, utf8.MaxRune + 1, 61},
	}
	for _, span := range ranges {
		for r := span.lo; r < span.hi; r += span.step {
			// ESC starts an escape sequence; termtext takes plain text.
			if !utf8.ValidRune(r) || r == '\x1b' {
				continue
			}
			for _, context := range contexts {
				agreeWithAnsi(t, context[0]+string(r)+context[1])
			}
		}
	}
}

func FuzzClustersAgreeWithAnsi(f *testing.F) {
	seeds := []string{
		"", "hello", cjk, family, flag, eAcute, mixedRow, keycap, "a\uFE0F",
		"\u2630", "\u2E3B", "\u0600", "\xff\xfe", "\r\n", "\x1b[31mred",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		clustersAgree(t, s)
		agreeWithAnsi(t, plainText(s))
	})
}
