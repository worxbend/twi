package render

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func TestRowsPreserveFullUsernameWhenNarrow(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "exceptionally_long_viewer_name",
		Type:        twitch.MessageTypeChat,
		Text:        "hello chat",
	}

	rows := Rows(msg, DefaultOptions(18))
	plain := rowsToPlain(rows)
	joined := strings.Join(plain, "")
	if !strings.Contains(joined, "exceptionally_long_viewer_name") {
		t.Fatalf("rows truncated username\nrows: %#v", plain)
	}
	if !strings.Contains(strings.ReplaceAll(joined, " ", ""), ":hellochat") {
		t.Fatalf("rows missing message content\nrows: %#v", plain)
	}
	for _, row := range rows {
		if row.Width() > 18 {
			t.Fatalf("row width = %d, want <= 18: %q", row.Width(), row.Plain())
		}
	}
}

func TestRowsExposeActionFragment(t *testing.T) {
	msg := twitch.ChatMessage{
		Timestamp:   time.Date(2026, 7, 1, 20, 0, 0, 0, time.Local),
		DisplayName: "dancer",
		Type:        twitch.MessageTypeAction,
		Text:        "waves at chat",
	}

	rows := Rows(msg, DefaultOptions(80))
	if got, want := rows[0].Plain(), "20:00 * dancer waves at chat"; got != want {
		t.Fatalf("row = %q, want %q", got, want)
	}
	if !hasKind(rows, FragmentAction) {
		t.Fatalf("rows missing %s fragment: %#v", FragmentAction, rows)
	}
}
