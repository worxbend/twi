package render

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	gempir "github.com/gempir/go-twitch-irc/v4"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/irc"
)

func TestRowsSnapshotNormalWidth(t *testing.T) {
	now := time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local)

	tests := []struct {
		name string
		msg  twitch.ChatMessage
		want []string
	}{
		{
			name: "normal with fragments",
			msg: twitch.ChatMessage{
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
			},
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

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := plainRows(tt.msg, 72); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("rows mismatch\n got: %#v\nwant: %#v", got, tt.want)
			}
		})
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
	if !reflect.DeepEqual(got, want) {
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

// TestChatMessageEscapeSequencesNeverReachTheTerminal covers the whole path a
// hostile chat message takes: an IRC PRIVMSG carrying raw ANSI escape
// sequences, normalized into a ChatMessage, then rendered.
//
// A terminal treats ESC (0x1b) in printed text as the start of a command, not
// as a character to show, so a chatter used to be able to clear every
// viewer's screen or rewrite their window title just by typing the right
// bytes into chat -- no interaction needed beyond the message being
// displayed. Both the normalizer and the render funnel strip these now.
func TestChatMessageEscapeSequencesNeverReachTheTerminal(t *testing.T) {
	hostile := "hey \x1b[2J\x1b]0;pwned\x07 there\x1b[31m"

	event := irc.NormalizePrivateMessage(gempir.PrivateMessage{
		ID:      "abc",
		Channel: "example",
		User:    gempir.User{Name: "chatter", DisplayName: "chat\x1b[5Bter"},
		Message: hostile,
		Time:    time.Date(2026, 7, 3, 9, 0, 0, 0, time.UTC),
	})

	msg := event.Message
	if strings.ContainsRune(msg.Text, 0x1b) {
		t.Fatalf("normalized message text still contains ESC: %q", msg.Text)
	}
	if strings.ContainsRune(msg.DisplayName, 0x1b) {
		t.Fatalf("normalized display name still contains ESC: %q", msg.DisplayName)
	}
	for _, fragment := range msg.Fragments {
		if strings.ContainsRune(fragment.Text, 0x1b) {
			t.Fatalf("fragment still contains ESC: %q", fragment.Text)
		}
	}

	// The rendered rows carry styling escapes of their own, so the check is
	// that none of the attacker's sequences survive, not that no ESC does.
	for _, row := range Rows(msg, DefaultOptions(80)) {
		plain := row.Plain()
		if strings.ContainsRune(plain, 0x1b) || strings.ContainsRune(plain, 0x07) {
			t.Fatalf("rendered row text contains a control character: %q", plain)
		}
		styled := row.TerminalString()
		for _, injected := range []string{"\x1b[2J", "\x1b]0;", "\x1b[5B"} {
			if strings.Contains(styled, injected) {
				t.Fatalf("rendered row passed %q through to the terminal:\n%q", injected, styled)
			}
		}
	}
}
