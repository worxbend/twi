package history

import (
	"context"
	"strings"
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

// TestRecordKindValues pins each typed kind to its persisted string, and the
// SQL kind filters to the same strings.
func TestRecordKindValues(t *testing.T) {
	kinds := map[recordKind]string{
		kindMessage: "message", kindUserNotice: "user_notice", kindSendResult: "send_result",
		kindMessageDeleted: "message_deleted", kindChatCleared: "chat_cleared", kindUserBanned: "user_banned",
		kindUserTimedOut: "user_timed_out", kindUserMessagesCleared: "user_messages_cleared",
	}
	for kind, want := range kinds {
		if string(kind) != want {
			t.Errorf("kind %q, want %q", kind, want)
		}
	}
	redactable := "kind IN ('" + string(kindMessage) + "','" + string(kindUserNotice) + "')"
	for name, sql := range map[string]string{"moderated rows": moderatedKindsSQL, "reply previews": replyPreviewsSQL("?")} {
		if !strings.Contains(sql, redactable) {
			t.Errorf("%s SQL %q lacks %q", name, sql, redactable)
		}
	}
	notice := "kind='" + string(kindUserNotice) + "'"
	for name, sql := range map[string]string{"erased notice": erasedNoticeSQL, "legacy notice": legacyNoticeErasedSQL} {
		if !strings.Contains(sql, notice) {
			t.Errorf("%s SQL %q lacks %q", name, sql, notice)
		}
	}
}

// TestRecordKindPredicates pins which persisted kinds each check accepts.
func TestRecordKindPredicates(t *testing.T) {
	want := map[string][4]bool{ // redactable, moderation, message deletion, user scoped
		"message":               {true, false, false, false},
		"user_notice":           {true, false, false, false},
		"notice":                {false, false, false, false},
		"moderation_action":     {false, false, false, false},
		"message_deleted":       {false, true, true, false},
		"chat_cleared":          {false, true, false, false},
		"user_banned":           {false, true, false, true},
		"user_timed_out":        {false, true, false, true},
		"user_messages_cleared": {false, true, false, true},
	}
	for _, kind := range persistedKinds {
		k := recordKind(kind)
		got := [4]bool{isRedactableKind(k), isModerationKind(k), isMessageDeletion(k), isUserScopedModeration(k)}
		if got != want[kind] {
			t.Errorf("%s predicates = %v, want %v", kind, got, want[kind])
		}
	}
}
