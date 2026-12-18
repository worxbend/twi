package widget

import (
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
)

func inspectFixture() twitch.ChatMessage {
	return twitch.ChatMessage{
		ID: "m1", Channel: "alpha", Type: twitch.MessageTypeChat,
		Timestamp:   time.Date(2026, 8, 1, 20, 15, 0, 0, time.UTC),
		DisplayName: "Nova", AuthorLogin: "nova_dev",
		Text: "hello there oauth:abcdefghijklmnopqrstuvwxyz0123",
	}
}

func TestInspectFieldsStopAtTheRowLimitAndRedact(t *testing.T) {
	message := inspectFixture()
	all := InspectFields(message, nil, 99)
	keys := make([]string, len(all))
	for i, field := range all {
		keys[i] = field.Key
	}
	if got, want := strings.Join(keys, ","), "message,author,badges,raw tags,text"; got != want {
		t.Fatalf("keys = %s, want %s", got, want)
	}
	if text := all[len(all)-1].Value; strings.Contains(text, "abcdefghij") || !strings.Contains(text, redactedMarker) {
		t.Errorf("text value = %q, want the token redacted", text)
	}
	if got := InspectFields(message, nil, 2); len(got) != 2 || got[1].Key != "author" {
		t.Errorf("InspectFields limited to 2 = %+v", got)
	}
	if got := InspectFields(message, nil, -1); len(got) != 0 {
		t.Errorf("InspectFields with no rows = %+v", got)
	}
}

func TestInspectLinesEndACutTableWithTheEllipsis(t *testing.T) {
	fields := InspectFields(inspectFixture(), nil, 99)
	const width = 80 // every value fits on its row
	full := InspectLines(fields, width, 99)
	if len(full) != len(fields) {
		t.Fatalf("an uncut table drew %d rows for %d fields", len(full), len(fields))
	}
	cut := InspectLines(fields, width, 3)
	if len(cut) != 3 || !strings.HasSuffix(cut[2].Text, Ellipsis) {
		t.Fatalf("a table cut to 3 rows = %+v, want its last row to end with %q", cut, Ellipsis)
	}
	if cut[0].Key != " message   " {
		t.Errorf("key column = %q, want the keys padded past the longest", cut[0].Key)
	}
	// One field past the rows is enough to know the table was cut.
	if limited := InspectLines(InspectFields(inspectFixture(), nil, 3+1), width, 3); !strings.HasSuffix(limited[2].Text, Ellipsis) {
		t.Errorf("a table of 3 rows from 4 fields = %+v, want it cut", limited)
	}
	if got := InspectLines(fields, width, 0); got != nil {
		t.Errorf("InspectLines at height 0 = %+v", got)
	}
}
