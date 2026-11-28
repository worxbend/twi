package history

import (
	"context"
	"testing"
	"time"
)

// persistedKinds are the events.kind values the store writes today. Stores on
// disk hold them, and SQL filters on them, so they never change.
var persistedKinds = []string{"message", "user_notice", "notice", "message_deleted", "chat_cleared", "user_banned", "user_timed_out", "user_messages_cleared", "moderation_action"}

// TestPersistedRecordKinds pins DATA-007's on-disk contract: the kind column
// and the payload type hold each record kind's exact string.
func TestPersistedRecordKinds(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	for i, kind := range persistedKinds {
		r := message("alpha", kind, at.Add(time.Duration(i)*time.Second))
		r.Type, r.TargetMessageID, r.TargetUserID = kind, "absent", "absent"
		if _, _, err := s.Append(ctx, r); err != nil {
			t.Fatalf("append %s: %v", kind, err)
		}
	}
	var want []string
	for _, kind := range persistedKinds {
		want = append(want, kind+" "+kind)
	}
	assertLines(t, "kinds", queryLines(t, s.db, "SELECT kind||' '||json_extract(payload,'$.type') FROM events ORDER BY seq"), want)
}
