package irc

import (
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

// runeMentionFragments is the rune-slice scan splitMentionFragments replaced.
// It stays here as the oracle the byte scan must match.
func runeMentionFragments(raw string) []twitch.MessageFragment {
	runes := []rune(textsafe.Display(raw))
	if len(runes) == 0 {
		return nil
	}
	var fragments []twitch.MessageFragment
	start := 0
	for i := 0; i < len(runes); {
		if runes[i] != '@' || i+1 >= len(runes) || !twitch.IsMentionRune(runes[i+1]) {
			i++
			continue
		}
		if i > start {
			fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentText, Text: string(runes[start:i])})
		}
		end := i + 2
		for end < len(runes) && twitch.IsMentionRune(runes[end]) {
			end++
		}
		fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentMention, Text: string(runes[i:end])})
		i, start = end, end
	}
	if start < len(runes) {
		fragments = append(fragments, twitch.MessageFragment{Type: twitch.FragmentText, Text: string(runes[start:])})
	}
	return fragments
}

func TestSplitMentionFragmentsMatchesRuneScan(t *testing.T) {
	for _, raw := range []string{
		"", "plain chat", "@", "hi @", "@alice", "hey @Alice!", "@@bob", "a@b@c",
		"@bob@alice", "hi @Zoë and @田中さん ok", "mail me@example.com", "@ space @_under",
		"bad \xff@utf8", "ctrl \x1b[31m@red\x1b[0m", "rtl \u202e@evil", "emoji 😀@x😀",
	} {
		got, want := splitMentionFragments(raw), runeMentionFragments(raw)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("splitMentionFragments(%q) = %#v, want %#v", raw, got, want)
		}
	}
}

func TestSplitMentionFragmentsWithoutAtAllocatesOnlyTheResult(t *testing.T) {
	plain := "just an ordinary chat line with no mention in it"
	if allocs := testing.AllocsPerRun(100, func() { _ = splitMentionFragments(plain) }); allocs > 1 {
		t.Fatalf("splitMentionFragments without @ allocs = %v, want at most 1", allocs)
	}
}

func TestParseBadgeInfo(t *testing.T) {
	tests := []struct {
		raw  string
		want map[string]string
	}{
		{"", map[string]string{}},
		{"subscriber/24", map[string]string{"subscriber": "24"}},
		{"subscriber/1,subscriber/2", map[string]string{"subscriber": "2"}},
		{"subscriber/3,predictions/blue,subscriber/4", map[string]string{"subscriber": "4", "predictions": "blue"}},
		{"broken,/5,founder/", map[string]string{"founder": ""}},
	}
	for _, tt := range tests {
		info := parseBadgeInfo(tt.raw)
		for _, setID := range []string{"subscriber", "predictions", "founder", "moderator", ""} {
			if got, want := info.lookup(setID), tt.want[setID]; got != want {
				t.Errorf("parseBadgeInfo(%q).lookup(%q) = %q, want %q", tt.raw, setID, got, want)
			}
		}
	}
}

func TestParseBadgesAllocations(t *testing.T) {
	if allocs := testing.AllocsPerRun(100, func() { _ = parseBadgeInfo("subscriber/24") }); allocs != 0 {
		t.Fatalf("single-entry parseBadgeInfo allocs = %v, want 0", allocs)
	}
	info := parseBadgeInfo("subscriber/24")
	raw := "moderator/1,subscriber/24,game-developer/alpha"
	if allocs := testing.AllocsPerRun(100, func() { _ = parseBadges(raw, info) }); allocs != 1 {
		t.Fatalf("parseBadges allocs = %v, want 1", allocs)
	}
	if got := parseBadges("no-slash", info); got != nil {
		t.Fatalf("parseBadges without a valid badge = %#v, want nil", got)
	}
}
