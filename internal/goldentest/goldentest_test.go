package goldentest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLineDiffReportsOnlyChangedLines(t *testing.T) {
	t.Parallel()
	got := LineDiff("a\nb\nc", "a\nB\nc\nd")
	want := "line 2:\n- b\n+ B\nline 4:\n- <missing>\n+ d\n"
	if got != want {
		t.Fatalf("LineDiff() = %q, want %q", got, want)
	}
}

func TestLineDiffBoundsTheReport(t *testing.T) {
	t.Parallel()
	got := LineDiff(strings.Repeat("a\n", 20), strings.Repeat("b\n", 20))
	if n := strings.Count(got, "line "); n != maxReportedLines {
		t.Fatalf("LineDiff reported %d lines, want %d:\n%s", n, maxReportedLines, got)
	}
	if !strings.HasSuffix(got, "... more differing lines omitted\n") {
		t.Fatalf("LineDiff() = %q, want the omission note last", got)
	}
}

// fatalTB records the first Fatalf and stops the assertion there, as
// testing.T does.
type fatalTB struct {
	testing.TB
	message string
}

type stopped struct{}

func (f *fatalTB) Helper() {}
func (f *fatalTB) Fatalf(format string, args ...any) {
	f.message = fmt.Sprintf(format, args...)
	panic(stopped{})
}

func (f *fatalTB) assert(path, got string) {
	defer func() {
		if r := recover(); r != nil && r != (stopped{}) {
			panic(r)
		}
	}()
	Assert(f, path, got)
}

// TestAssertWritesWhileUpdatingAndComparesOtherwise covers the environment
// switch, the write, a match and a mismatch report. It sets the environment
// and pins the -update flag, so it does not run in parallel, and it still
// passes when this package runs with -update.
func TestAssertWritesWhileUpdatingAndComparesOtherwise(t *testing.T) {
	updateFlag := *update
	*update = false
	t.Cleanup(func() { *update = updateFlag })
	path := filepath.Join(t.TempDir(), "nested", "out.golden")
	t.Setenv(updateEnv, "1")
	if !Updating() {
		t.Fatalf("Updating() = false with %s=1", updateEnv)
	}
	Assert(t, path, "a\nb\n")
	if written, err := os.ReadFile(path); err != nil || string(written) != "a\nb\n" {
		t.Fatalf("golden = %q, %v; want the written output", written, err)
	}

	t.Setenv(updateEnv, "")
	if Updating() {
		t.Fatalf("Updating() = true with %s empty and no -update", updateEnv)
	}
	Assert(t, path, "a\nb\n")
	var tb fatalTB
	tb.assert(path, "a\nB\n")
	if !strings.Contains(tb.message, path+" differs") || !strings.Contains(tb.message, "line 2:\n- b\n+ B\n") {
		t.Fatalf("mismatch report = %q, want the path and the changed line", tb.message)
	}
	tb = fatalTB{}
	tb.assert(filepath.Join(t.TempDir(), "missing.golden"), "x")
	if !strings.Contains(tb.message, "read golden") {
		t.Fatalf("missing golden report = %q, want a read failure", tb.message)
	}
}
