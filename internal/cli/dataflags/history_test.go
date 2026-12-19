package dataflags

import (
	"testing"

	"github.com/worxbend/twi/internal/history"
)

// The --max-bytes default is spelled for flag help; it must still be the
// budget a new store records.
func TestDefaultHistoryBudgetIsStoreDefault(t *testing.T) {
	t.Parallel()
	if budget, err := ParseByteBudget(DefaultHistoryBudget); err != nil || budget != history.DefaultMaxBytes {
		t.Fatal(budget, err)
	}
}

func TestParseAuthor(t *testing.T) {
	t.Parallel()
	valid := []struct {
		in, want string
	}{
		{"alice", "alice"},
		{"Alice", "alice"},
		{"@Alice", "alice"},
		{" @Alice_123 ", "alice_123"},
	}
	for _, tc := range valid {
		got, err := ParseAuthor(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseAuthor(%q) = %q, %v; want %q, nil", tc.in, got, err, tc.want)
		}
	}
	invalid := []string{"", "   ", "@", "@ ", "@ alice", "#alice", "@#alice", "@@alice", "alice!bob", "aaaaaaaaaaaaaaaaaaaaaaaaaa"}
	for _, in := range invalid {
		if got, err := ParseAuthor(in); err == nil {
			t.Errorf("ParseAuthor(%q) = %q, nil; want error", in, got)
		}
	}
}
