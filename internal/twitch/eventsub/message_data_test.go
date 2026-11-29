package eventsub

import (
	"slices"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

// The IRC adapter tags emote 25 with this ref and leaves badge refs empty
// (irc normalize_test.go pins it). EventSub must hand the renderer the same values, so
// an emote or badge has one identity whichever transport delivered it
// (NET-023).
var ircEmote25Ref = twitch.AssetRef{
	Kind: twitch.AssetKindTwitchEmote,
	ID:   "25",
	URL:  "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0",
}

const assetRefPayload = `{"broadcaster_user_login":"alpha","message_id":"m1","notice_type":"resub",` +
	`"badges":[{"set_id":"subscriber","id":"12","info":"13"}],"source_badges":[{"set_id":"moderator","id":"1"}],` +
	`"message":{"text":"hello Kappa","fragments":[{"type":"text","text":"hello "},{"type":"emote","text":"Kappa","emote":{"id":"25"}}]}}`

func TestNormalizeGivesEmotesAndBadgesTheIRCAssetRefs(t *testing.T) {
	tests := []struct {
		subscription string
		parts        func(twitch.Event) ([]twitch.MessageFragment, []twitch.Badge, []twitch.Badge)
	}{
		{subscription: "channel.chat.message", parts: func(event twitch.Event) ([]twitch.MessageFragment, []twitch.Badge, []twitch.Badge) {
			return event.Message.Fragments, event.Message.Badges, event.Message.SourceBadges
		}},
		{subscription: "channel.chat.notification", parts: func(event twitch.Event) ([]twitch.MessageFragment, []twitch.Badge, []twitch.Badge) {
			return event.UserNotice.Fragments, event.UserNotice.Badges, event.UserNotice.SourceBadges
		}},
	}
	for _, tt := range tests {
		t.Run(tt.subscription, func(t *testing.T) {
			event, err := normalize(controlFrame(tt.subscription, assetRefPayload))
			if err != nil {
				t.Fatal(err)
			}
			fragments, badges, sourceBadges := tt.parts(event)
			if len(fragments) != 2 || len(badges) != 1 || len(sourceBadges) != 1 {
				t.Fatalf("fragments=%+v badges=%+v source badges=%+v", fragments, badges, sourceBadges)
			}
			if got := fragments[1].Ref; got != ircEmote25Ref {
				t.Fatalf("emote ref = %#v, want the IRC ref %#v", got, ircEmote25Ref)
			}
			for _, badge := range slices.Concat(badges, sourceBadges) {
				if badge.Ref != (twitch.AssetRef{}) {
					t.Fatalf("badge %s/%s ref = %#v, want empty as IRC leaves it", badge.SetID, badge.ID, badge.Ref)
				}
			}
		})
	}
}
