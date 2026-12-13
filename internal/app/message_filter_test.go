package app

import (
	"fmt"
	"testing"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

type messageFilterMatchCase struct {
	name         string
	message      twitch.ChatMessage
	filter       timeline.MessageFilter
	mentionLogin string
	want         bool
}

var messageFilterMatchCases = []messageFilterMatchCase{
	{
		name:         "mention matches configured user",
		message:      twitch.ChatMessage{Text: "hello @twi_bot"},
		filter:       timeline.MessageFilterMentions,
		mentionLogin: "twi_bot",
		want:         true,
	},
	{
		name:         "mention matches adjacent mention after another mention",
		message:      twitch.ChatMessage{Text: "@someone_else@twi_bot"},
		filter:       timeline.MessageFilterMentions,
		mentionLogin: "twi_bot",
		want:         true,
	},
	{
		name: "mention rejects other users when configured",
		message: twitch.ChatMessage{
			Fragments: []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@someone_else"}},
		},
		filter:       timeline.MessageFilterMentions,
		mentionLogin: "twi_bot",
		want:         false,
	},
	{
		name: "mention matches any mention without configured user",
		message: twitch.ChatMessage{
			Fragments: []twitch.MessageFragment{{Type: twitch.FragmentMention, Text: "@viewer"}},
		},
		filter: timeline.MessageFilterMentions,
		want:   true,
	},
	{
		name:    "role matches broadcaster badge",
		message: twitch.ChatMessage{Badges: []twitch.Badge{{SetID: "broadcaster", ID: "1"}}},
		filter:  timeline.MessageFilterRoles,
		want:    true,
	},
	{
		name:    "role matches moderator badge",
		message: twitch.ChatMessage{Badges: []twitch.Badge{{SetID: "moderator", ID: "1"}}},
		filter:  timeline.MessageFilterRoles,
		want:    true,
	},
	{
		name:    "role matches vip badge",
		message: twitch.ChatMessage{Badges: []twitch.Badge{{SetID: "vip", ID: "1"}}},
		filter:  timeline.MessageFilterRoles,
		want:    true,
	},
	{
		name:    "role rejects ordinary subscriber badge",
		message: twitch.ChatMessage{Badges: []twitch.Badge{{SetID: "subscriber", ID: "12"}}},
		filter:  timeline.MessageFilterRoles,
		want:    false,
	},
	{
		name:    "notice matches notice rows",
		message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, Text: "slow mode enabled"},
		filter:  timeline.MessageFilterNotices,
		want:    true,
	},
	{
		name:    "notice matches system rows",
		message: twitch.ChatMessage{Type: twitch.MessageTypeSystem, Text: "system event"},
		filter:  timeline.MessageFilterNotices,
		want:    true,
	},
	{
		name: "error matches error-tagged system row",
		message: twitch.ChatMessage{
			Type:    twitch.MessageTypeSystem,
			Text:    "transport event",
			RawTags: map[string]string{"level": "error"},
		},
		filter: timeline.MessageFilterErrors,
		want:   true,
	},
	{
		name:    "error matches notice failure text",
		message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, Text: "Twitch IRC authentication failed"},
		filter:  timeline.MessageFilterErrors,
		want:    true,
	},
	{
		name: "error matches normalized notice id without raw tags",
		message: twitch.ChatMessage{
			ID:   "login_failed",
			Type: twitch.MessageTypeNotice,
			Text: "Twitch IRC notice",
		},
		filter: timeline.MessageFilterErrors,
		want:   true,
	},
	{
		name:    "error rejects routine notice",
		message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, Text: "slow mode enabled"},
		filter:  timeline.MessageFilterErrors,
		want:    false,
	},
}

func TestMessageFilterMatching(t *testing.T) {
	for _, tt := range messageFilterMatchCases {
		t.Run(tt.name, func(t *testing.T) {
			traits := timeline.ClassifyMessage(tt.message, timeline.MentionTarget(tt.mentionLogin))
			if filters := timeline.MessageFilterSet(tt.filter); filters.Matches(traits) != tt.want {
				t.Fatalf("Matches(ClassifyMessage()) = %v, want %v", filters.Matches(traits), tt.want)
			}
		})
	}
}

func TestMessageTraitBitsMatchFilters(t *testing.T) {
	if timeline.TraitMentionsSelf != timeline.MessageTraits(timeline.MessageFilterMentions) ||
		timeline.TraitHasRole != timeline.MessageTraits(timeline.MessageFilterRoles) ||
		timeline.TraitIsNotice != timeline.MessageTraits(timeline.MessageFilterNotices) ||
		timeline.TraitIsError != timeline.MessageTraits(timeline.MessageFilterErrors) {
		t.Fatal("message trait bits drifted from message filter bits")
	}
}

func TestMessageFilterSetMatchesAnyEnabledFilter(t *testing.T) {
	filters := timeline.MessageFilterSet(timeline.MessageFilterMentions | timeline.MessageFilterRoles)
	message := twitch.ChatMessage{
		ID:     "role-1",
		Badges: []twitch.Badge{{SetID: "vip", ID: "1"}},
		Text:   "plain role message",
	}

	traits := timeline.ClassifyMessage(message, timeline.MentionTarget("twi_bot"))
	if !filters.Matches(traits) {
		t.Fatal("combined filter rejected role message, want OR matching")
	}

	filters = timeline.MessageFilterSet(timeline.MessageFilterMentions)
	if filters.Matches(traits) {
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
	traits := timeline.ClassifyMessage(message, timeline.MentionTarget(""))
	filters := timeline.MessageFilterSet(timeline.MessageFilterErrors)
	if !filters.Matches(traits) {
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
	filters := timeline.MessageFilterSet(timeline.MessageFilterErrors)
	if !filters.Matches(state.timeline.traits[0]) {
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
	h := newMockHarness(t, "example", config.Default(), nil)
	state := h.channel("example")
	state.timeline.seedSettled([]twitch.ChatMessage{{
		ID:   "m",
		Text: "hello @alice",
		Type: twitch.MessageTypeChat,
	}})
	state.timeline.syncMentionLogin("bob")
	state.messageFilters.Toggle(timeline.MessageFilterMentions)
	if state.messageFilters.Matches(state.timeline.traits[0]) {
		t.Fatal("mention filter matched @alice while login is bob")
	}
	state.timeline.syncMentionLogin("alice")
	if !state.messageFilters.Matches(state.timeline.traits[0]) {
		t.Fatal("mention filter missed @alice after login changed to alice")
	}
	state.timeline.messages[0].Text = "no mention here"
	state.timeline.syncMentionLogin("alice")
	if !state.messageFilters.Matches(state.timeline.traits[0]) {
		t.Fatal("traits recomputed without a mention login change")
	}
}
