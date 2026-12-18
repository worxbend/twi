package render

import (
	"reflect"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsUseEmoteTokenFallbacksWithoutFragments(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "viewer",
		Text:        "hello Kappa there",
		Type:        twitch.MessageTypeChat,
		Emotes:      []twitch.Emote{{ID: "25", Name: "Kappa", Start: 6, End: 10}},
	}

	rows := Rows(msg, DefaultOptions(80))
	if got, want := rows[0].Plain(), "20:00 viewer: hello Kappa there"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}
	if !hasKind(rows, FragmentEmoteFallback) {
		t.Fatalf("rows missing %s fragment: %#v", FragmentEmoteFallback, rows)
	}
}

func TestRowsSortEmoteTokenFallbacksByRange(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "viewer",
		Text:        "Kappa hi Keepo",
		Type:        twitch.MessageTypeChat,
		Emotes: []twitch.Emote{
			{ID: "1902", Name: "Keepo", Start: 9, End: 13},
			{ID: "25", Name: "Kappa", Start: 0, End: 4},
		},
	}

	rows := Rows(msg, DefaultOptions(80))
	if got, want := rows[0].Plain(), "20:00 viewer: Kappa hi Keepo"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}
	if got, want := countKind(rows, FragmentEmoteFallback), 2; got != want {
		t.Fatalf("emote fallback count = %d, want %d: %#v", got, want, rows)
	}
}

func TestRowsKeepTokenFragmentsAtomicWhenWrapping(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "viewer",
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: "hello x "},
			{Type: twitch.FragmentMention, Text: "@bob"},
			{Type: twitch.FragmentText, Text: " xx "},
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
		},
	}

	rows := Rows(msg, DefaultOptions(25))
	want := []string{
		"20:00 viewer: hello x ",
		"              @bob xx ",
		"              Kappa",
	}
	if got := rowsToPlain(rows); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows mismatch\n got: %#v\nwant: %#v", got, want)
	}
	if mention, ok := firstKind(rows, FragmentMention); !ok || mention.Text != "@bob" {
		t.Fatalf("mention fragment = %#v, %v; want whole @bob", mention, ok)
	}
	if emote, ok := firstKind(rows, FragmentEmoteFallback); !ok || emote.Text != "Kappa" {
		t.Fatalf("emote fragment = %#v, %v; want whole Kappa", emote, ok)
	}
}

func TestRowsKeepAdjacentFixedWidthFallbacksSeparate(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "emoji_fan",
		Type:        twitch.MessageTypeChat,
		Text:        "😀😀",
	}
	opts := DefaultOptions(80)
	opts.Assets = FallbackAssetOptions()
	opts.Assets.ShowAvatars = false

	rows := Rows(msg, opts)
	if got, want := countKind(rows, FragmentEmojiFallback), 2; got != want {
		t.Fatalf("emoji fallback count = %d, want %d: %#v", got, want, rows)
	}
	if got, want := rows[0].Plain(), "20:00 emoji_fan: 😀😀"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind == FragmentEmojiFallback && fragment.Width() != 2 {
				t.Fatalf("emoji width = %d, want 2: %#v", fragment.Width(), fragment)
			}
		}
	}
}

func TestSplitSegmentedRequiresMentionLeftBoundary(t *testing.T) {
	opts := DefaultOptions(80).normalized()
	tests := []struct {
		name        string
		text        string
		wantMention string
	}{
		{"at start of text", "@someone hi", "@someone"},
		{"after a space", "hi @someone", "@someone"},
		{"inside an email address", "user@example.com", ""},
		{"directly after a letter", "a@b", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mention := ""
			for _, piece := range splitSegmented(tt.text, nil, opts) {
				if piece.fragment.Kind == FragmentMention {
					mention = piece.fragment.Text
				}
			}
			if mention != tt.wantMention {
				t.Fatalf("splitSegmented(%q) mention = %q, want %q", tt.text, mention, tt.wantMention)
			}
		})
	}
}

func TestIsMentionPartRejectsMultiRuneCombiningClusters(t *testing.T) {
	cases := []struct {
		cluster string
		want    bool
	}{
		{"a", true},
		{"_", true},
		{"ë", true},
		{"", false},
		{"e\u0301", false},
		{"1\ufe0f\u20e3", false},
	}
	for _, tc := range cases {
		if got := isMentionPart(tc.cluster); got != tc.want {
			t.Fatalf("isMentionPart(%q) = %v, want %v", tc.cluster, got, tc.want)
		}
	}

	opts := DefaultOptions(80).normalized()
	var mentions []string
	for _, piece := range splitSegmented("@ae\u0301 @Zoë @1\ufe0f\u20e3", nil, opts) {
		if piece.fragment.Kind == FragmentMention {
			mentions = append(mentions, piece.fragment.Text)
		}
	}
	want := []string{"@a", "@Zoë"}
	if !reflect.DeepEqual(mentions, want) {
		t.Fatalf("mentions = %#v, want %#v", mentions, want)
	}
}
