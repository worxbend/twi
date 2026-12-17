package render

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata goldens from the current renderer")

const rowsGoldenPath = "testdata/rows.golden"

// goldenNow anchors every relative timestamp and author-meta duration in the
// golden, so the file does not depend on when the test runs.
var goldenNow = time.Date(2026, 7, 1, 20, 0, 0, 0, time.UTC)

// goldenClock is the timestamp of most golden messages.
var goldenClock = goldenNow.Add(-18 * time.Minute)

type goldenFixture struct {
	name           string
	msg            twitch.ChatMessage
	meta           AuthorMeta
	continuesGroup bool
}

// TestRowsGolden pins Rows across every layout, a spread of widths and every
// message shape the renderer distinguishes. The T-064 split of message.go
// must keep testdata/rows.golden byte-identical. After a deliberate render
// change, regenerate it with:
//
//	go test ./internal/render -run TestRowsGolden -update
func TestRowsGolden(t *testing.T) {
	useUTCLocal(t)
	var out strings.Builder
	for _, layout := range []display.LayoutMode{display.LayoutInline, display.LayoutGrouped, display.LayoutCompact} {
		for _, width := range []int{8, 24, 40, 80} {
			for _, fixture := range goldenFixtures() {
				fmt.Fprintf(&out, "=== %s w=%d %s\n", layout, width, fixture.name)
				writeGoldenRows(&out, Rows(fixture.msg, goldenOptions(layout, width, fixture)))
			}
		}
	}
	assertGolden(t, rowsGoldenPath, out.String())
}

// TestRowsFitRequestedWidth pins the UI-023 width budget: every layout, every
// golden fixture, and every width Rows is willing to lay out. A row wider
// than the request is what makes the app drop colours.
func TestRowsFitRequestedWidth(t *testing.T) {
	for _, layout := range []display.LayoutMode{display.LayoutInline, display.LayoutGrouped, display.LayoutCompact} {
		for width := MinimumWidth; width <= 30; width++ {
			for _, fixture := range goldenFixtures() {
				opts := goldenOptions(layout, width, fixture)
				for _, row := range Rows(fixture.msg, opts) {
					if got := row.Width(); got > width {
						t.Fatalf("layout %s width %d fixture %s: row width %d > %d: %q",
							layout, width, fixture.name, got, width, row.Plain())
					}
				}
			}
		}
	}
}

func goldenOptions(layout display.LayoutMode, width int, fixture goldenFixture) Options {
	opts := DefaultOptions(width)
	opts.Layout = layout
	opts.Assets = FallbackAssetOptions()
	opts.FullUsername = true
	opts.HighlightEmotes = true
	opts.ContinuesGroup = fixture.continuesGroup
	opts.Meta = fixture.meta
	opts.Meta.Now = goldenNow
	return opts
}

// goldenFixtures lists every golden message in the order the golden file
// records them.
func goldenFixtures() []goldenFixture {
	return slices.Concat(goldenCoreFixtures(), goldenRichFixtures())
}

// goldenChat is a chat message from TwiBot at goldenClock.
func goldenChat(text string) twitch.ChatMessage {
	return twitch.ChatMessage{
		Timestamp:   goldenClock,
		AuthorID:    "1001",
		AuthorLogin: "twibot",
		DisplayName: "TwiBot",
		Type:        twitch.MessageTypeChat,
		Text:        text,
	}
}

// goldenCoreFixtures covers the message types and states: chat, action,
// notice, system, deleted, reply and first message.
func goldenCoreFixtures() []goldenFixture {
	plain := goldenChat("hello chat, how is everyone doing tonight?")
	plain.Badges = []twitch.Badge{{SetID: "broadcaster", ID: "1"}, {SetID: "subscriber", ID: "12"}}

	action := goldenChat("dances wildly across the stage")
	action.Type = twitch.MessageTypeAction

	notice := twitch.ChatMessage{Timestamp: goldenClock, Type: twitch.MessageTypeNotice, Text: "Now hosting example."}
	system := twitch.ChatMessage{Type: twitch.MessageTypeSystem, Text: "connected to #example"}

	deleted := goldenChat("this message was removed")
	deleted.Deleted = true

	reply := goldenChat("@viewer yes it is")
	reply.Timestamp = goldenNow.Add(-2 * time.Minute)
	reply.Reply = &twitch.Reply{ParentAuthor: "Viewer", ParentText: "is   the\nstream live?"}

	first := goldenChat("hi everyone, first time here")
	first.FirstMessage = true

	return []goldenFixture{
		{name: "plain", msg: plain},
		{name: "action", msg: action},
		{name: "notice", msg: notice},
		{name: "system", msg: system},
		{name: "deleted", msg: deleted},
		{name: "reply", msg: reply},
		{name: "first-message", msg: first},
	}
}

// goldenRichFixtures covers message bodies and author context: emote ranges,
// EventSub fragments, emoji, CJK text, mentions, author meta and grouping.
func goldenRichFixtures() []goldenFixture {
	ircEmotes := goldenChat("Kappa hello Kappa PogChamp")
	ircEmotes.Emotes = []twitch.Emote{
		{ID: "25", Name: "Kappa", Start: 12, End: 16},
		{ID: "25", Name: "Kappa", Start: 0, End: 4},
		{ID: "88", Name: "PogChamp", Start: 18, End: 25},
		{ID: "99", Name: "OutOfRange", Start: 30, End: 34},
	}

	eventSub := goldenChat("")
	eventSub.Fragments = []twitch.MessageFragment{
		{Type: twitch.FragmentText, Text: "gg "},
		{Type: twitch.FragmentMention, Text: "@streamer"},
		{Type: twitch.FragmentText, Text: " "},
		{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{ID: "25"}},
		{Type: twitch.FragmentText, Text: " "},
		{Type: twitch.FragmentEmote, Ref: twitch.AssetRef{ID: "emotesv2_abc"}},
		{Type: twitch.FragmentText, Text: " "},
		{Type: twitch.FragmentEmoji, Text: "😀"},
		{Type: twitch.FragmentText, Text: " "},
		{Type: twitch.FragmentBits, Text: "cheer100", Bits: 100},
	}

	cjk := goldenChat("こんにちは世界、今日はいい天気ですね")
	cjk.AuthorLogin = "nihongo_user"
	cjk.DisplayName = "日本語ユーザー"

	return []goldenFixture{
		{name: "irc-emote-range", msg: ircEmotes},
		{name: "eventsub-fragments", msg: eventSub},
		{name: "emoji", msg: goldenChat("hi ☕️ 👍🏽 👩\u200d💻 🇺🇸 ♥️")},
		{name: "cjk", msg: cjk},
		{name: "mention-in-email", msg: goldenChat("mail me at someone@example.com or ping @mod_team")},
		{name: "author-meta", msg: goldenChat("back again"), meta: AuthorMeta{
			Role:             "mod",
			SubscribedMonths: 14,
			FollowKnown:      true,
			FollowsSince:     goldenNow.Add(-400 * 24 * time.Hour),
			FirstSeen:        goldenNow.Add(-3 * time.Hour),
		}},
		{name: "continues-group", msg: goldenChat("and one more thing"), continuesGroup: true},
	}
}

// writeGoldenRows records each row's plain text and every fragment's kind,
// width, style and asset ref. Text is %q-quoted so zero-width joiners and
// variation selectors stay visible in review.
func writeGoldenRows(out *strings.Builder, rows []Row) {
	for i, row := range rows {
		fmt.Fprintf(out, "row %d %q\n", i, row.Plain())
		for _, fragment := range row.Fragments {
			fmt.Fprintf(out, "  %s %q w=%d%s%s\n", fragment.Kind, fragment.Text, fragment.WidthCells,
				goldenStyle(fragment.Style), goldenRef(fragment.Ref))
		}
	}
}

func goldenStyle(style FragmentStyle) string {
	var b strings.Builder
	if style.Foreground != "" {
		b.WriteString(" fg=" + style.Foreground)
	}
	if style.Background != "" {
		b.WriteString(" bg=" + style.Background)
	}
	if style.Bold {
		b.WriteString(" bold")
	}
	if style.Italic {
		b.WriteString(" italic")
	}
	if style.Strikethrough {
		b.WriteString(" strike")
	}
	return b.String()
}

func goldenRef(ref twitch.AssetRef) string {
	if ref == (twitch.AssetRef{}) {
		return ""
	}
	return fmt.Sprintf(" ref=%s:%s:%s", ref.Kind, ref.ID, ref.URL)
}

// useUTCLocal pins time.Local for the test, because timestampText formats in
// the local zone. Render tests do not run in parallel, so the swap is safe.
func useUTCLocal(t *testing.T) {
	t.Helper()
	saved := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = saved })
}

func assertGolden(t *testing.T, path, got string) {
	t.Helper()
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (create it with -update)", path, err)
	}
	if got == string(want) {
		return
	}
	line, gotLine, wantLine := firstDifferentLine(got, string(want))
	t.Fatalf("%s differs at line %d\n got: %s\nwant: %s\nregenerate with -update only for a deliberate render change", path, line, gotLine, wantLine)
}

func firstDifferentLine(got, want string) (line int, gotLine, wantLine string) {
	gotLines := strings.Split(got, "\n")
	wantLines := strings.Split(want, "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		gotLine, wantLine = lineAt(gotLines, i), lineAt(wantLines, i)
		if gotLine != wantLine {
			return i + 1, gotLine, wantLine
		}
	}
	return 0, "", ""
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "<missing>"
}
