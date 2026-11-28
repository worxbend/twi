package history

import (
	"context"
	"fmt"
	"os"
	"testing"

	"modernc.org/sqlite"
)

// The scaling tests compare one operation at these two store sizes.
const perfSmallStore, perfLargeStore = 5_000, 50_000

// pageGrowthLimit bounds how many more pages an operation that must not scale
// with the store may read at perfLargeStore rows than at perfSmallStore rows.
// Index descents deepen by about one level over that range (measured 1.05x
// to 1.35x); a channel walk per reply or per user reads 8x to 10x.
const pageGrowthLimit = 2

// perfBudgets reports whether wall-clock budgets apply. They are opt-in with
// TWI_PERF_BUDGETS=1, which the non-blocking CI perf-evidence job sets: on a
// shared host, load decides wall time more than the code does.
func perfBudgets() bool { return os.Getenv("TWI_PERF_BUDGETS") == "1" }

// pageReads returns how many database pages SQLite fetched, from its page
// cache or from disk, while run ran. The count depends on the data and the
// statements, not on host load. The writer pool holds one connection
// (SetMaxOpenConns(1)), so its counters cover every statement run issues.
func pageReads(t *testing.T, s *Store, run func()) int {
	t.Helper()
	takePageReads(t, s)
	run()
	return takePageReads(t, s)
}

// takePageReads returns and zeroes the writer connection's page fetch count.
func takePageReads(t *testing.T, s *Store) int {
	t.Helper()
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var pages int
	err = conn.Raw(func(driverConn any) error {
		status, ok := driverConn.(sqlite.DBStatus)
		if !ok {
			return fmt.Errorf("driver connection %T reports no page counts", driverConn)
		}
		for _, op := range []sqlite.DBStatusOp{sqlite.DBStatusCacheHit, sqlite.DBStatusCacheMiss} {
			count, _, err := status.Status(op, true)
			if err != nil {
				return err
			}
			pages += count
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// assertPagesDoNotScale fails when operation read pageGrowthLimit times more
// pages at perfLargeStore rows than at perfSmallStore rows.
func assertPagesDoNotScale(t *testing.T, operation string, atSmall, atLarge int) {
	t.Helper()
	t.Logf("%s read %d pages at %d rows, %d pages at %d rows", operation, atSmall, perfSmallStore, atLarge, perfLargeStore)
	if atSmall == 0 {
		t.Fatalf("%s read no pages; the page counters are not live", operation)
	}
	if ratio := float64(atLarge) / float64(atSmall); ratio >= pageGrowthLimit {
		t.Fatalf("%s reads pages in proportion to store size: ratio %.2f (want < %d)", operation, ratio, pageGrowthLimit)
	}
}
