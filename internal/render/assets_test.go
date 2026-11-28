package render

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsDeriveEmoteFragmentIDFromTwitchCDNURL(t *testing.T) {
	rawURL := "https://static-cdn.jtvnw.net/emoticons/v2/emotesv2_299397e0339249f8a1b50f0affb044d8/default/dark/1.0#e=0"
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "viewer",
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: "sent "},
			{Type: twitch.FragmentEmote, Text: "Party", Ref: twitch.AssetRef{Kind: "twitch_emote", URL: rawURL}},
		},
	}
	opts := DefaultOptions(80)
	opts.Assets = FallbackAssetOptions()

	rows := Rows(msg, opts)

	emote, ok := firstKind(rows, FragmentEmoteFallback)
	if !ok {
		t.Fatalf("rows missing emote fragment: %#v", rows)
	}
	if got, want := emote.Ref.ID, "emotesv2_299397e0339249f8a1b50f0affb044d8"; got != want {
		t.Fatalf("emote ref ID = %q, want %q", got, want)
	}
	if got := emote.Ref.URL; got != rawURL {
		t.Fatalf("emote ref URL = %q, want original fragment URL %q", got, rawURL)
	}
}

func TestRowsReserveStableAssetFallbackWidths(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		AuthorID:    "user-1",
		AvatarURL:   "https://static-cdn.example/avatar.png",
		DisplayName: "Alice_Liddell",
		AuthorColor: "#9146ff",
		Badges:      []twitch.Badge{{SetID: "moderator", ID: "1"}},
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: "hello "},
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
			{Type: twitch.FragmentText, Text: " "},
			{Type: twitch.FragmentEmoji, Text: "😀"},
		},
	}
	opts := DefaultOptions(80)
	opts.Assets = FallbackAssetOptions()
	// This case is about the fixed-width text fallbacks, so it pins the text
	// badge mode rather than riding on whatever the default happens to be.
	opts.Badges = display.BadgeModeText

	rows := Rows(msg, opts)
	if got := rows[0].Plain(); !strings.Contains(got, "[AL] 20:00 [mod] ") {
		t.Fatalf("row missing intentional avatar/badge fallback: %q", got)
	}

	checks := []struct {
		kind FragmentKind
		want int
		ref  twitch.AssetRef
	}{
		{kind: FragmentAvatar, want: 5, ref: twitch.AssetRef{Kind: "avatar", ID: "user-1", URL: "https://static-cdn.example/avatar.png"}},
		{kind: FragmentBadge, want: 6, ref: twitch.AssetRef{Kind: "badge", ID: "moderator/1"}},
		{kind: FragmentEmoteFallback, want: 6, ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
		{kind: FragmentEmojiFallback, want: 2, ref: twitch.AssetRef{Kind: "emoji", ID: "1f600"}},
	}
	for _, check := range checks {
		fragment, ok := firstKind(rows, check.kind)
		if !ok {
			t.Fatalf("rows missing %s fragment: %#v", check.kind, rows)
		}
		if got := fragment.Width(); got != check.want {
			t.Fatalf("%s width = %d, want %d: %#v", check.kind, got, check.want, fragment)
		}
		if got := textWidth(fragmentFallbackText(fragment)); got != check.want {
			t.Fatalf("%s fallback display width = %d, want %d: %q", check.kind, got, check.want, fragmentFallbackText(fragment))
		}
		if fragment.Ref != check.ref {
			t.Fatalf("%s ref = %#v, want %#v", check.kind, fragment.Ref, check.ref)
		}
	}
}

func TestRowsNoImageFallbackOutputIsIntentional(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "twi_bot",
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
			{Type: twitch.FragmentText, Text: " "},
			{Type: twitch.FragmentEmoji, Text: "😀"},
		},
	}
	opts := DefaultOptions(80)
	opts.Assets = FallbackAssetOptions()

	rows := Rows(msg, opts)
	want := []string{"[TB] 20:00 twi_bot: Kappa  😀"}
	if got := rowsToPlain(rows); !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback rows mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestRowsMapEmojiAssetKeysAndPreserveGoldenFallback(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "emoji_fan",
		Type:        twitch.MessageTypeChat,
		Text:        "hi ☕️ 👍🏽 👩‍💻 👨‍👩‍👧‍👦 🇺🇸 1️⃣ ♥️",
	}
	opts := DefaultOptions(120)
	opts.Assets.ShowAvatars = false

	rows := Rows(msg, opts)
	golden, err := os.ReadFile("testdata/emoji_rows.golden")
	if err != nil {
		t.Fatalf("read emoji golden: %v", err)
	}
	if got, want := strings.Join(rowsToPlain(rows), "\n")+"\n", string(golden); got != want {
		t.Fatalf("emoji rows mismatch\n got: %q\nwant: %q", got, want)
	}

	wantRefs := []string{
		"2615",
		"1f44d-1f3fd",
		"1f469-200d-1f4bb",
		"1f468-200d-1f469-200d-1f467-200d-1f466",
		"1f1fa-1f1f8",
		"31-20e3",
		"2665",
	}
	var gotRefs []string
	var gotFallbacks []string
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind != FragmentEmojiFallback {
				continue
			}
			gotRefs = append(gotRefs, fragment.Ref.ID)
			gotFallbacks = append(gotFallbacks, fragment.Text)
		}
	}
	if !reflect.DeepEqual(gotRefs, wantRefs) {
		t.Fatalf("emoji refs = %#v, want %#v", gotRefs, wantRefs)
	}
	wantFallbacks := []string{"☕️", "👍🏽", "👩‍💻", "👨‍👩‍👧‍👦", "🇺🇸", "1️⃣", "♥️"}
	if !reflect.DeepEqual(gotFallbacks, wantFallbacks) {
		t.Fatalf("emoji fallbacks = %#v, want %#v", gotFallbacks, wantFallbacks)
	}
}
