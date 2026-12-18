package sqlite

import (
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/goldentest"
)

// redactionSQLGolden pins the exact text of the legacy redaction fragments and
// the statements built from them (DATA-011), and of every statement that
// reads or writes a payload JSON path (DATA-008). Schema 6 reads, the frozen
// migrations and the stored search triggers execute this text, so a refactor
// must keep it byte for byte.
const redactionSQLGolden = "testdata/redaction_sql.golden"

func redactionSQLFragments() []struct{ name, sql string } {
	legacy := schemaRedactionPersisted - 1
	current := schemaRedactionPersisted
	return []struct{ name, sql string }{
		{"legacyNoticeIdentity", legacyNoticeIdentitySQL(eventAlias)},
		{"effectiveDeletedSQL", effectiveDeletedSQL(eventAlias)},
		{"replyRedactionSQL", replyRedactionSQL()},
		{"erasedNoticeSQL", erasedNoticeSQL},
		{"legacyNoticeErasedSQL", legacyNoticeErasedSQL},
		{"protectedPayloadColumns legacy", protectedPayloadColumns(legacy)},
		{"protectedPayloadColumns current", protectedPayloadColumns(current)},
		{"visibleMessageSQL legacy", visibleMessageSQL(legacy)},
		{"visibleMessageSQL current", visibleMessageSQL(current)},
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
	t.Log("redaction SQL must stay byte-identical: the frozen migrations and stored search triggers execute it")
	goldentest.Assert(t, redactionSQLGolden, got.String())
}
