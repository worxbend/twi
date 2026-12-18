package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/history/historytest"
	"github.com/worxbend/twi/internal/history/sqlite"
)

func TestStoreMeetsReaderContract(t *testing.T) {
	historytest.RunReaderContract(t, func(t *testing.T) (history.Reader, history.Writer) {
		s, err := sqlite.OpenWriterContext(t.Context(), filepath.Join(t.TempDir(), "private", "history.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s, s
	})
}
