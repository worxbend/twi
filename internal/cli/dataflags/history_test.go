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
