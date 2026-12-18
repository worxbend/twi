package eventsub

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/adaptertest"
)

const hostile = adaptertest.Hostile

func hostileFrame(t *testing.T, kind string, event map[string]any) envelope {
	t.Helper()
	payload, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return controlFrame(kind, string(payload))
}

func hostileBadges() []map[string]any {
	return []map[string]any{{"set_id": adaptertest.HostileBadgeSet, "id": adaptertest.HostileBadgeVersion, "info": hostile}}
}

func hostileBody() map[string]any {
	return map[string]any{
		"text": hostile,
		"fragments": []map[string]any{
			{"type": "text", "text": hostile},
			{"type": "emote", "text": hostile, "emote": map[string]any{"id": "25"}},
			{"type": "mention", "text": "@" + hostile, "mention": map[string]any{"user_id": "7"}},
		},
	}
}

func hostileChatMessage(text string) map[string]any {
	body := hostileBody()
	body["text"] = text
	return map[string]any{
		"broadcaster_user_id": "1", "broadcaster_user_login": "alpha",
		"chatter_user_id": "2", "chatter_user_login": "viewer" + hostile, "chatter_user_name": "Viewer" + hostile,
		"message_id": "chat", "message": body,
		"badges": hostileBadges(), "source_badges": hostileBadges(),
		"reply": map[string]any{
			"parent_message_id": "parent", "parent_user_id": "3",
			"parent_user_login": "parent" + hostile, "parent_user_name": "Parent" + hostile,
			"parent_message_body": hostile,
		},
	}
}

func hostileModeration(action string, details map[string]any) map[string]any {
	field := action
	switch action {
	case "add_blocked_term":
		field = "automod_terms"
	case "approve_unban_request":
		field = "unban_request"
	}
	return map[string]any{
		"broadcaster_user_id": "1", "broadcaster_user_login": "alpha",
		"moderator_user_id": "2", "moderator_user_login": "mod" + hostile, "moderator_user_name": "Mod" + hostile,
		"action": action, field: details,
	}
}

// TestEventSubNormalizeEscapesEveryDisplayField pins NET-001: EventSub used
// to copy chatter names, message text, reply bodies, system messages,
// fragment text, badge info, moderation reasons and parameters verbatim.
func TestEventSubNormalizeEscapesEveryDisplayField(t *testing.T) {
	target := map[string]any{"user_id": "3", "user_login": "target" + hostile, "user_name": "Target" + hostile}
	withTarget := func(extra map[string]any) map[string]any {
		details := maps.Clone(target)
		maps.Copy(details, extra)
		return details
	}
	frames := map[string]envelope{
		"chat message": hostileFrame(t, "channel.chat.message", hostileChatMessage(hostile)),
		"chat action":  hostileFrame(t, "channel.chat.message", hostileChatMessage("\x01ACTION "+hostile+"\x01")),
		"notification": hostileFrame(t, "channel.chat.notification", map[string]any{
			"broadcaster_user_id": "1", "broadcaster_user_login": "alpha",
			"chatter_user_id": "2", "chatter_user_login": "viewer" + hostile, "chatter_user_name": "Viewer" + hostile,
			"message_id": "notice", "notice_type": "sub_gift", "system_message": hostile,
			"message": hostileBody(), "badges": hostileBadges(), "source_badges": hostileBadges(),
			"sub_gift": map[string]any{"recipient_user_id": "4", "recipient_user_login": "recipient" + hostile, "sub_tier": hostile},
		}),
		"raid notification": hostileFrame(t, "channel.chat.notification", map[string]any{
			"broadcaster_user_login": "alpha", "message_id": "raid", "notice_type": "raid", "system_message": hostile,
			"raid": map[string]any{"user_id": "5", "user_login": "raider" + hostile, "viewer_count": 3},
		}),
		"ban": hostileFrame(t, "channel.moderate", hostileModeration("ban", withTarget(map[string]any{"reason": hostile}))),
		"warn": hostileFrame(t, "channel.moderate", hostileModeration("warn", withTarget(map[string]any{
			"reason": hostile, "chat_rules_cited": []string{hostile},
		}))),
		"blocked term": hostileFrame(t, "channel.moderate", hostileModeration("add_blocked_term", map[string]any{
			"action": hostile, "list": hostile, "terms": []string{hostile, hostile}, "from_automod": true,
		})),
		"unban request": hostileFrame(t, "channel.moderate", hostileModeration("approve_unban_request", withTarget(map[string]any{
			"is_approved": true, "moderator_message": hostile,
		}))),
		"held message": hostileFrame(t, "channel.chat.user_message_hold", map[string]any{
			"broadcaster_user_id": "1", "broadcaster_user_login": "alpha", "user_id": "2", "message_id": "held",
		}),
		"held message update": hostileFrame(t, "channel.chat.user_message_update", map[string]any{
			"broadcaster_user_id": "1", "broadcaster_user_login": "alpha", "user_id": "2", "message_id": "held", "status": hostile,
		}),
		"message delete": hostileFrame(t, "channel.chat.message_delete", map[string]any{
			"broadcaster_user_id": "1", "broadcaster_user_login": "alpha", "target_user_id": "2", "message_id": "del",
		}),
		"unknown moderate action": hostileFrame(t, "channel.moderate", hostileModeration("custom_"+hostile, nil)),
	}
	for name, frame := range frames {
		t.Run(name, func(t *testing.T) {
			event, err := normalize(frame)
			if err != nil {
				t.Fatal(err)
			}
			adaptertest.AssertDisplaySafe(t, event)
		})
	}
}

// TestEventSubSanitizedFieldsKeepTheirText guards against the escape test
// passing because a field was dropped rather than sanitized.
func TestEventSubSanitizedFieldsKeepTheirText(t *testing.T) {
	want := textsafe.Display(hostile)
	event, err := normalize(hostileFrame(t, "channel.chat.message", hostileChatMessage(hostile)))
	if err != nil {
		t.Fatal(err)
	}
	message := event.Message
	got := []string{message.Text, message.Fragments[0].Text, message.Reply.ParentText}
	for _, value := range got {
		if value != want {
			t.Errorf("sanitized field = %q, want %q", value, want)
		}
	}
	// The IRC escape test holds its adapter to the same badge.
	for _, badges := range [][]twitch.Badge{message.Badges, message.SourceBadges} {
		if !slices.Equal(badges, []twitch.Badge{adaptertest.SafeHostileBadge()}) {
			t.Errorf("badges = %+v, want %+v", badges, adaptertest.SafeHostileBadge())
		}
	}
	if message.DisplayName != "Viewer"+want || message.AuthorLogin != "viewer"+want {
		t.Errorf("author = %q/%q, want sanitized names", message.DisplayName, message.AuthorLogin)
	}

	event, err = normalize(hostileFrame(t, "channel.chat.message", hostileChatMessage("\x01ACTION "+hostile+"\x01")))
	if err != nil {
		t.Fatal(err)
	}
	if event.Message.Type != twitch.MessageTypeAction || event.Message.Text != want {
		t.Errorf("action = %q (%s), want %q (action)", event.Message.Text, event.Message.Type, want)
	}

	event, err = normalize(hostileFrame(t, "channel.moderate", hostileModeration("warn", map[string]any{
		"user_login": "target", "reason": hostile, "chat_rules_cited": []string{hostile},
	})))
	if err != nil {
		t.Fatal(err)
	}
	if event.Moderation.Reason != want || event.Moderation.Parameters["cited_rule_0"] != want {
		t.Errorf("moderation = %+v, want sanitized reason and parameters", event.Moderation)
	}

	sanitized := sanitizeModeration(twitch.ModerationEvent{Action: "custom_" + hostile, Text: hostile})
	if sanitized.Action != "custom_"+want || sanitized.Text != want {
		t.Errorf("sanitizeModeration = %+v, want sanitized Action and Text", sanitized)
	}
}
