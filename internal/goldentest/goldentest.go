// Package goldentest compares test output with golden files. A package that
// pins output this way imports it instead of declaring its own -update flag,
// so every golden shares one flag, one environment switch and one bounded
// diff report. It is stdlib only, and only _test.go files import it (ARCH-021).
package goldentest

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// updateEnv, set to 1, rewrites the goldens of every package that uses this
// one, as in `TWI_UPDATE_GOLDENS=1 go test ./...`.
const updateEnv = "TWI_UPDATE_GOLDENS"

var update = flag.Bool("update", false, "rewrite golden files from the current output (or set "+updateEnv+"=1)")

// maxReportedLines bounds the mismatch report so a shifted frame does not
// flood the test log.
const maxReportedLines = 12

// Updating reports whether this run rewrites golden files: -update was given
// or updateEnv is 1.
func Updating() bool {
	return *update || os.Getenv(updateEnv) == "1"
}

// Assert fails tb unless got equals the golden file at path. While Updating
// it writes got to path instead, creating the directory.
func Assert(tb testing.TB, path, got string) {
	tb.Helper()
	AssertBytes(tb, path, []byte(got))
}

// AssertBytes is Assert for output held as bytes.
func AssertBytes(tb testing.TB, path string, got []byte) {
	tb.Helper()
	if Updating() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			tb.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		tb.Fatalf("read golden %s: %v (create it with -update or %s=1)", path, err, updateEnv)
	}
	if !bytes.Equal(got, want) {
		tb.Fatalf("%s differs (-want +got):\n%s\nregenerate with -update or %s=1 only for a deliberate change, and review the diff",
			path, LineDiff(string(want), string(got)), updateEnv)
	}
}

// LineDiff lists the lines that differ between want and got, by line number,
// stopping after maxReportedLines.
func LineDiff(want, got string) string {
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")
	var report strings.Builder
	reported := 0
	for i := range max(len(wantLines), len(gotLines)) {
		wantLine, gotLine := lineOrMissing(wantLines, i), lineOrMissing(gotLines, i)
		if wantLine == gotLine {
			continue
		}
		if reported == maxReportedLines {
			report.WriteString("... more differing lines omitted\n")
			break
		}
		fmt.Fprintf(&report, "line %d:\n- %s\n+ %s\n", i+1, wantLine, gotLine)
		reported++
	}
	return report.String()
}

func lineOrMissing(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "<missing>"
}
