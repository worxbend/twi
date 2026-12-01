package app

import (
	"fmt"
	"testing"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestMessageFilterMatching(t *testing.T) {
	tests := []struct {
		name         string
		message      twitch.ChatMessage
		filter       messageFilter
		mentionLogin string
		want         bool
	}{
		{
			name: "mention matches configured user",
			message: twitch.ChatMessage{
				Text: "hello @twi_bot",
			},
			filter:       messageFilterMentions,
			mentionLogin: "twi_bot",
			want:         true,
		},
		{
			name: "mention matches adjacent mention after another mention",
			message: twitch.ChatMessage{
				Text: "@someone_else@twi_bot",
			},
			filter:       messageFilterMentions,
			mentionLogin: "twi_bot",
			want:         true,
		},
		{
			name: "mention rejects other users when configured",
			message: twitch.ChatMessage{
				Fragments: []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@someone_else"}},
			},
			filter:       messageFilterMentions,
			mentionLogin: "twi_bot",
			want:         false,
		},
		{
			name: "mention matches any mention without configured user",
			message: twitch.ChatMessage{
				Fragments: []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@viewer"}},
			},
			filter: messageFilterMentions,
			want:   true,
		},
		{
			name: "role matches broadcaster badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "broadcaster", ID: "1"}},
			},
			filter: messageFilterRoles,
			want:   true,
		},
		{
			name: "role matches moderator badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "moderator", ID: "1"}},
			},
			filter: messageFilterRoles,
			want:   true,
		},
		{
			name: "role matches vip badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "vip", ID: "1"}},
			},
			filter: messageFilterRoles,
			want:   true,
		},
		{
			name: "role rejects ordinary subscriber badge",
			message: twitch.ChatMessage{
				Badges: []twitch.Badge{{SetID: "subscriber", ID: "12"}},
			},
			filter: messageFilterRoles,
			want:   false,
		},
		{
			name: "notice matches notice rows",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeNotice,
				Text: "slow mode enabled",
			},
			filter: messageFilterNotices,
			want:   true,
		},
		{
			name: "notice matches system rows",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeSystem,
				Text: "system event",
			},
			filter: messageFilterNotices,
			want:   true,
		},
		{
			name: "error matches error-tagged system row",
			message: twitch.ChatMessage{
				Type:    twitch.MessageTypeSystem,
				Text:    "transport event",
				RawTags: map[string]string{"level": "error"},
			},
			filter: messageFilterErrors,
			want:   true,
		},
		{
			name: "error matches notice failure text",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeNotice,
				Text: "Twitch IRC authentication failed",
			},
			filter: messageFilterErrors,
			want:   true,
		},
		{
			name: "error matches normalized notice id without raw tags",
			message: twitch.ChatMessage{
				ID:   "login_failed",
				Type: twitch.MessageTypeNotice,
				Text: "Twitch IRC notice",
			},
			filter: messageFilterErrors,
			want:   true,
		},
		{
			name: "error rejects routine notice",
			message: twitch.ChatMessage{
				Type: twitch.MessageTypeNotice,
				Text: "slow mode enabled",
			},
			filter: messageFilterErrors,
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			traits := classifyMessage(tt.message, timeline.MentionTarget(tt.mentionLogin))
			if got := messageFilterSet(tt.filter).matches(traits); got != tt.want {
				t.Fatalf("matches(classifyMessage()) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMessageTraitBitsMatchFilters(t *testing.T) {
	if traitMentionsSelf != messageTraits(messageFilterMentions) ||
		traitHasRole != messageTraits(messageFilterRoles) ||
		traitIsNotice != messageTraits(messageFilterNotices) ||
		traitIsError != messageTraits(messageFilterErrors) {
		t.Fatal("message trait bits drifted from message filter bits")
	}
}

func TestMessageFilterSetMatchesAnyEnabledFilter(t *testing.T) {
	filters := messageFilterSet(messageFilterMentions | messageFilterRoles)
	message := twitch.ChatMessage{
		ID:     "role-1",
		Badges: []twitch.Badge{{SetID: "vip", ID: "1"}},
		Text:   "plain role message",
	}

	traits := classifyMessage(message, timeline.MentionTarget("twi_bot"))
	if !filters.matches(traits) {
		t.Fatal("combined filter rejected role message, want OR matching")
	}

	filters = messageFilterSet(messageFilterMentions)
	if filters.matches(traits) {
		t.Fatal("mention-only filter matched role-only message")
	}
}

// TestErrorFilterMatchesNoticeMsgIDRawTag is the filter half of livechat's
// TestMessageFromNoticeMatchesErrorFilterByRawTagAndLeavesIDEmpty: a notice
// keeps Twitch's msg-id only in RawTags, with no failure word in its text.
func TestErrorFilterMatchesNoticeMsgIDRawTag(t *testing.T) {
	message := twitch.ChatMessage{
		Type:    twitch.MessageTypeNotice,
		Text:    "Twitch notice",
		RawTags: map[string]string{"msg-id": "login_failed"},
	}
	traits := classifyMessage(message, timeline.MentionTarget(""))
	if !messageFilterSet(messageFilterErrors).matches(traits) {
		t.Fatalf("notice did not match the error filter from its msg-id raw tag: %#v", message)
	}
}

func TestMessageFilterKeepsErrorTraitAfterTagParking(t *testing.T) {
	state := &channelState{name: "example"}
	state.timeline.seedSettled([]twitch.ChatMessage{{
		ID:      "e",
		Type:    twitch.MessageTypeSystem,
		Text:    "transport event",
		RawTags: map[string]string{"level": "error"},
	}})
	if len(state.timeline.messages[0].RawTags) != 0 {
		t.Fatal("settled message kept its tag map")
	}
	state.timeline.syncMentionLogin("someone-else")
	if !messageFilterSet(messageFilterErrors).matches(state.timeline.traits[0]) {
		t.Fatal("error trait dropped after tags were parked and the login changed")
	}
	if got := state.timeline.tagsForInspect(state.timeline.messages[0])["level"]; got != "error" {
		t.Fatalf("inspect tags level = %q, want error", got)
	}
}

func TestMessageFilterDropsRawTagsPastTheNewestWindow(t *testing.T) {
	state := &channelState{name: "example"}
	total := retainedRawTagMessages + 5
	messages := make([]twitch.ChatMessage, total)
	for i := range messages {
		messages[i] = twitch.ChatMessage{
			ID:      fmt.Sprintf("m-%d", i),
			RawTags: map[string]string{"room-id": fmt.Sprintf("%d", i)},
		}
	}
	state.timeline.seedSettled(messages)
	if got := len(state.timeline.rawTags); got != retainedRawTagMessages {
		t.Fatalf("parked tag maps = %d, want %d", got, retainedRawTagMessages)
	}
	if tags := state.timeline.tagsForInspect(state.timeline.messages[0]); len(tags) != 0 {
		t.Fatalf("oldest message kept tags %#v", tags)
	}
	newest := state.timeline.messages[total-1]
	if got := state.timeline.tagsForInspect(newest)["room-id"]; got != fmt.Sprintf("%d", total-1) {
		t.Fatalf("newest room-id = %q, want %d", got, total-1)
	}
	if len(newest.RawTags) != 0 {
		t.Fatal("newest message still holds RawTags")
	}
}

func TestMessageTraitsReclassifyOnlyWhenMentionLoginChanges(t *testing.T) {
	model := newMockModel("example", config.Default())
	state := activeChannelState(model)
	state.timeline.seedSettled([]twitch.ChatMessage{{
		ID:   "m",
		Text: "hello @alice",
		Type: twitch.MessageTypeChat,
	}})
	state.timeline.syncMentionLogin("bob")
	state.messageFilters.toggle(messageFilterMentions)
	if state.messageFilters.matches(state.timeline.traits[0]) {
		t.Fatal("mention filter matched @alice while login is bob")
	}
	state.timeline.syncMentionLogin("alice")
	if !state.messageFilters.matches(state.timeline.traits[0]) {
		t.Fatal("mention filter missed @alice after login changed to alice")
	}
	state.timeline.messages[0].Text = "no mention here"
	state.timeline.syncMentionLogin("alice")
	if !state.messageFilters.matches(state.timeline.traits[0]) {
		t.Fatal("traits recomputed without a mention login change")
	}
}
