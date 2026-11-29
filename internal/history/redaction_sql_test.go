package history

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateRedactionSQL = flag.Bool("update", false, "rewrite testdata/redaction_sql.golden from the current fragments")

// redactionSQLGolden pins the exact text of the legacy redaction fragments and
// the statements built from them (DATA-011), and of every statement that
// reads or writes a payload JSON path (DATA-008). Schema 6 reads, the frozen
// migrations and the stored search triggers execute this text, so a refactor
// must keep it byte for byte.
const redactionSQLGolden = "testdata/redaction_sql.golden"

func redactionSQLFragments() []struct{ name, sql string } {
	legacy := &Store{schema: schemaRedactionPersisted - 1}
	current := &Store{schema: schemaRedactionPersisted}
	return []struct{ name, sql string }{
		{"legacyNoticeIdentity", legacyNoticeIdentitySQL(eventAlias)},
		{"effectiveDeletedSQL", effectiveDeletedSQL(eventAlias)},
		{"replyRedactionSQL", replyRedactionSQL()},
		{"erasedNoticeSQL", erasedNoticeSQL},
		{"legacyNoticeErasedSQL", legacyNoticeErasedSQL},
		{"protectedPayloadColumns legacy", legacy.protectedPayloadColumns()},
		{"protectedPayloadColumns current", current.protectedPayloadColumns()},
		{"visibleMessageSQL legacy", legacy.visibleMessageSQL()},
		{"visibleMessageSQL current", current.visibleMessageSQL()},
		{"redactRowsSQL", redactRowsSQL("{predicate}")},
		{"replyPreviewsSQL", replyPreviewsSQL("{parents}")},
		{"searchSchemaDDL", searchSchemaDDL},
		{"reconcileBoundariesSQL", reconcileBoundariesSQL},
		{"reconcileRemovedRowsSQL", reconcileRemovedRowsSQL},
		{"reconcileReplyPreviewsSQL", reconcileReplyPreviewsSQL},
		{"backfillModerationColumnsSQL", backfillModerationColumnsSQL()},
		{"blankDeletedReplyPreviewsSQL", blankDeletedReplyPreviewsSQL},
	}
}

func TestRedactionSQLFragmentsAreStable(t *testing.T) {
	var got strings.Builder
	for _, fragment := range redactionSQLFragments() {
		got.WriteString("== " + fragment.name + "\n" + fragment.sql + "\n")
	}
	if *updateRedactionSQL {
		if err := os.MkdirAll(filepath.Dir(redactionSQLGolden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(redactionSQLGolden, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(redactionSQLGolden)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Fatalf("redaction SQL changed; it must stay byte-identical\ngot:\n%s\nwant:\n%s", got.String(), want)
	}
}
