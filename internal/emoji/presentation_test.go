package emoji

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// TestEmojiPresentationTableMatchesEmojiData re-reads the pinned Unicode
// data file, independently of gen_presentation.go, and checks every code
// point against the generated table. A newer emoji-data.txt without a rerun
// of go generate fails here.
func TestEmojiPresentationTableMatchesEmojiData(t *testing.T) {
	t.Parallel()
	want := readEmojiPresentation(t, "testdata/emoji-data.txt")
	mismatches := 0
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if got := defaultsToEmoji(r); got != want[r] {
			if mismatches < 10 {
				t.Errorf("defaultsToEmoji(%U) = %v, emoji-data.txt says %v", r, got, want[r])
			}
			mismatches++
		}
	}
	if mismatches > 0 {
		t.Fatalf("%d code points disagree with emoji-data.txt; run go generate ./internal/emoji", mismatches)
	}
	for i := 1; i < len(emojiPresentation); i++ {
		if prev, next := emojiPresentation[i-1], emojiPresentation[i]; prev.hi+1 >= next.lo {
			t.Errorf("ranges %d and %d are out of order or touch: %X..%X, %X..%X", i-1, i, prev.lo, prev.hi, next.lo, next.hi)
		}
	}
}

// readEmojiPresentation returns, per code point, whether the file gives it
// Emoji_Presentation=Yes.
func readEmojiPresentation(t *testing.T, name string) []bool {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	set := make([]bool, unicode.MaxRune+1)
	entries := 0
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		data, _, _ := strings.Cut(scanner.Text(), "#")
		fields := strings.Split(data, ";")
		if len(fields) != 2 || strings.TrimSpace(fields[1]) != "Emoji_Presentation" {
			continue
		}
		first, last, _ := strings.Cut(strings.TrimSpace(fields[0]), "..")
		if last == "" {
			last = first
		}
		lo, errLo := strconv.ParseUint(first, 16, 32)
		hi, errHi := strconv.ParseUint(last, 16, 32)
		if errLo != nil || errHi != nil || lo > hi || hi > unicode.MaxRune {
			t.Fatalf("%s: bad Emoji_Presentation entry %q", name, scanner.Text())
		}
		for r := lo; r <= hi; r++ {
			set[r] = true
		}
		entries++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if entries == 0 {
		t.Fatalf("%s: no Emoji_Presentation entries", name)
	}
	return set
}
