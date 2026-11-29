package output

import (
	"bytes"
	"encoding/json"
	"github.com/worxbend/twi/internal/automation/fromtwitch"
	"github.com/worxbend/twi/internal/twitch"
	"strings"
	"testing"
	"time"
)

func TestOutputContract(t *testing.T) {
	e := twitch.Event{Kind: twitch.EventMessage, Message: twitch.ChatMessage{ID: "m", Channel: "#Alpha", AuthorLogin: "user", Text: "hello\n\x1b[2J\u202eend", RawTags: map[string]string{"oauth": "secret"}, Timestamp: time.Now()}}
	r, ok := fromtwitch.Record(e, time.Now(), "irc")
	if !ok {
		t.Fatal("missing message")
	}
	var b bytes.Buffer
	if err := Write(&b, r, "jsonl", false); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["cursor"] != nil || got["schema_version"] != float64(1) || strings.Contains(b.String(), "secret") {
		t.Fatalf("bad DTO: %s", b.String())
	}
	b.Reset()
	if err := Write(&b, r, "text", true); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(b.String(), "\x1b\u202e") || strings.Count(b.String(), "\n") != 1 || !strings.Contains(b.String(), `\n`) {
		t.Fatalf("unsafe text %q", b.String())
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }
func TestShortOutputWrite(t *testing.T) {
	r, _ := fromtwitch.Record(twitch.Event{Kind: twitch.EventMessage}, time.Now(), "irc")
	for _, format := range []string{"jsonl", "text"} {
		if err := Write(shortWriter{}, r, format, false); err == nil {
			t.Fatal("short write accepted", format)
		}
	}
}
