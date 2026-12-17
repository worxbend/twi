package render

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

// rowsSnapshotCase is one message and the plain rows Rows renders for it.
type rowsSnapshotCase struct {
	name string
	msg  twitch.ChatMessage
	want []string
}

func TestRowsSnapshotNormalWidth(t *testing.T) {
	for _, tt := range normalWidthSnapshotCases(time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local)) {
		t.Run(tt.name, func(t *testing.T) {
			if got := plainRows(tt.msg, 72); !slices.Equal(got, tt.want) {
				t.Fatalf("rows mismatch\n got: %#v\nwant: %#v", got, tt.want)
			}
		})
	}
}

// normalWidthSnapshotCases covers one message of every shape Rows
// distinguishes, each short enough to fit a 72-cell row.
func normalWidthSnapshotCases(now time.Time) []rowsSnapshotCase {
	return []rowsSnapshotCase{
		{
			name: "normal with fragments",
			msg:  fragmentSnapshotMessage(now),
			// Badges default to single-cell glyphs; display.BadgeModeText still
			// renders "[moderator]" (see TestBadgeModesRenderBadgesDifferently).
			want: []string{"20:00 ⚔ alice: hello @bob 😀 Kappa"},
		},
		{
			name: "reply",
			msg: twitch.ChatMessage{
				Timestamp:   now.Add(time.Minute),
				DisplayName: "carol",
				Type:        twitch.MessageTypeChat,
				Text:        "thanks for the context",
				Reply: &twitch.Reply{
					ParentAuthor: "bob",
					ParentText:   "original text",
				},
			},
			want: []string{"20:01 carol: reply to bob: original text thanks for the context"},
		},
		{
			name: "action",
			msg: twitch.ChatMessage{
				Timestamp:   now.Add(2 * time.Minute),
				DisplayName: "dancer",
				Type:        twitch.MessageTypeAction,
				Text:        "waves at chat",
			},
			want: []string{"20:02 * dancer waves at chat"},
		},
		{
			name: "notice",
			msg: twitch.ChatMessage{
				Timestamp: now.Add(3 * time.Minute),
				Type:      twitch.MessageTypeNotice,
				Text:      "scheduled maintenance",
			},
			want: []string{"20:03 notice: [notice] scheduled maintenance"},
		},
		{
			name: "deleted",
			msg: twitch.ChatMessage{
				Timestamp:   now.Add(4 * time.Minute),
				DisplayName: "mod",
				Type:        twitch.MessageTypeChat,
				Deleted:     true,
				Text:        "removed text",
			},
			want: []string{"20:04 mod: [message deleted]"},
		},
	}
}

// fragmentSnapshotMessage is a badged chat message whose body arrives as typed
// fragments: text, a mention, an emoji and an emote.
func fragmentSnapshotMessage(now time.Time) twitch.ChatMessage {
	return twitch.ChatMessage{
		Timestamp:   now,
		DisplayName: "alice",
		AuthorColor: "#222222",
		Badges:      []twitch.Badge{{SetID: "moderator", ID: "1"}},
		Type:        twitch.MessageTypeChat,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: "hello "},
			{Type: twitch.FragmentMention, Text: "@bob"},
			{Type: twitch.FragmentText, Text: " "},
			{Type: twitch.FragmentEmoji, Text: "😀"},
			{Type: twitch.FragmentText, Text: " "},
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}},
		},
	}
}

func TestRowsSnapshotNarrowWrapping(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "longviewer",
		Type:        twitch.MessageTypeChat,
		Text:        "one two three four five six",
	}

	// Breaks fall between words, not through them. Chat is prose, and a
	// message split as "one two th / ree four f / ive six" is materially
	// harder to read at the speed a busy channel moves.
	want := []string{
		"20:00 longviewer: one two ",
		"                  three ",
		"                  four five ",
		"                  six",
	}

	got := plainRows(msg, 28)
	if !slices.Equal(got, want) {
		t.Fatalf("rows mismatch\n got: %#v\nwant: %#v", got, want)
	}
	for _, row := range Rows(msg, DefaultOptions(28)) {
		if !utf8.ValidString(row.Plain()) {
			t.Fatalf("row is invalid UTF-8: %q", row.Plain())
		}
		if row.Width() > 28 {
			t.Fatalf("row width = %d, want <= 28: %q", row.Width(), row.Plain())
		}
	}
}

func TestRowsExposeRepresentativeFragmentKinds(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "alice",
		AuthorColor: "#111111",
		Badges:      []twitch.Badge{{SetID: "vip", ID: "1"}},
		Type:        twitch.MessageTypeNotice,
		Text:        "@bob 😀",
		Reply:       &twitch.Reply{ParentAuthor: "mod", ParentText: "please check"},
	}

	rows := Rows(msg, DefaultOptions(80))
	for _, kind := range []FragmentKind{
		FragmentTimestamp,
		FragmentBadge,
		FragmentUsername,
		FragmentText,
		FragmentMention,
		FragmentReply,
		FragmentNotice,
		FragmentEmojiFallback,
	} {
		if !hasKind(rows, kind) {
			t.Fatalf("rows missing %s fragment: %#v", kind, rows)
		}
	}

	username, ok := firstKind(rows, FragmentUsername)
	if !ok {
		t.Fatal("username fragment missing")
	}
	if got, notWant := username.Style.Foreground, theme.DefaultPalette().Foreground; got == notWant {
		t.Fatalf("username color = fallback %q, want a stable identity color", got)
	}
	if styled := rows[0].TerminalString(); styled == "" || !strings.Contains(styled, "alice") {
		t.Fatalf("styled row missing username: %q", styled)
	}
}

func plainRows(msg twitch.ChatMessage, width int) []string {
	rows := Rows(msg, DefaultOptions(width))
	return rowsToPlain(rows)
}

func rowsToPlain(rows []Row) []string {
	plain := make([]string, 0, len(rows))
	for _, row := range rows {
		plain = append(plain, row.Plain())
	}
	return plain
}

func hasKind(rows []Row, kind FragmentKind) bool {
	_, ok := firstKind(rows, kind)
	return ok
}

func firstKind(rows []Row, kind FragmentKind) (Fragment, bool) {
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind == kind {
				return fragment, true
			}
		}
	}
	return Fragment{}, false
}

func countKind(rows []Row, kind FragmentKind) int {
	count := 0
	for _, row := range rows {
		for _, fragment := range row.Fragments {
			if fragment.Kind == kind {
				count++
			}
		}
	}
	return count
}

// TestChatMessageEscapeSequencesNeverReachTheTerminal covers the render
// funnel. Adapters strip terminal controls before a ChatMessage exists;
// render strips again because every visible fragment passes through
// textsafe.Display on the way to the terminal. The fixture still contains
// the sequences, so this fails if that funnel stops stripping.
//
// A terminal treats ESC (0x1b) as a command, not a character. A chatter used
// to be able to clear every viewer's screen or rewrite their window title
// just by typing the bytes into chat.
func TestChatMessageEscapeSequencesNeverReachTheTerminal(t *testing.T) {
	hostile := "hey \x1b[2J\x1b]0;pwned\x07 there\x1b[31m"
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC),
		ID:          "abc",
		Channel:     "example",
		AuthorLogin: "chatter",
		DisplayName: "chat\x1b[5Bter",
		Type:        twitch.MessageTypeChat,
		Text:        hostile,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: hostile},
		},
	}
	if !strings.ContainsRune(msg.DisplayName, 0x1b) || !strings.ContainsRune(msg.Fragments[0].Text, 0x1b) {
		t.Fatal("fixture lost its ESC bytes; this test is the render funnel, not a pre-stripped message")
	}

	// Rows carry styling escapes of their own, so the check is that none of
	// the attacker's sequences survive, not that no ESC does.
	for _, row := range Rows(msg, DefaultOptions(80)) {
		plain := row.Plain()
		if strings.ContainsRune(plain, 0x1b) || strings.ContainsRune(plain, 0x07) {
			t.Fatalf("rendered row text contains a control character: %q", plain)
		}
		if !strings.Contains(plain, "chat[5Bter") || !strings.Contains(plain, "hey ") || !strings.Contains(plain, " there") {
			t.Fatalf("rendered row dropped the printable text: %q", plain)
		}
		styled := row.TerminalString()
		for _, injected := range []string{"\x1b[2J", "\x1b]0;", "\x1b[5B"} {
			if strings.Contains(styled, injected) {
				t.Fatalf("rendered row passed %q through to the terminal:\n%q", injected, styled)
			}
		}
	}
}
