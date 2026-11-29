package history

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

// storedPayloadJSONPaths lists every payload path history SQL reads or writes.
var storedPayloadJSONPaths = []string{
	"$.text",
	"$.fragments",
	"$.system_text",
	"$.notice_parameters",
	"$.deleted",
	"$.reason",
	"$.target_user_id",
	"$.author.id",
	"$.author.login",
	"$.reply",
	"$.reply.parent_id",
	"$.reply.text",
}

// populatedRecord sets every payload field history SQL reads or writes.
func populatedRecord() automation.Record {
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	return automation.Record{
		SchemaVersion:    1,
		Type:             "user_notice",
		ID:               "m1",
		Channel:          automation.Channel{ID: "c1", Login: "alpha"},
		Author:           automation.Author{ID: "u1", Login: "viewer", DisplayName: "Viewer"},
		Text:             "body",
		Fragments:        []automation.Fragment{{Type: "text", Text: "body"}},
		SystemText:       "system",
		NoticeParameters: map[string]string{"msg-param-months": "3"},
		Reason:           "sub",
		TargetUserID:     "u2",
		Reply:            &automation.Reply{ParentID: "p1", AuthorLogin: "parent", Text: "parent body"},
		EventAt:          at,
		ReceivedAt:       at,
		TimeSource:       "event",
		Transport:        "irc",
		Source:           automation.SourceHistory,
	}
}

// TestStoredPayloadJSONPathsExist pins DATA-008: the stored payload is the
// JSON of automation.Record, so every path history SQL filters, indexes or
// redacts on must resolve in it. Renaming a public JSON tag fails here
// instead of silently breaking moderation, search or redaction.
func TestStoredPayloadJSONPathsExist(t *testing.T) {
	payload, err := json.Marshal(populatedRecord())
	if err != nil {
		t.Fatal(err)
	}
	db := fixture(t).db
	for _, path := range storedPayloadJSONPaths {
		var resolved bool
		if err := db.QueryRow("SELECT json_extract(?,?) IS NOT NULL", string(payload), path).Scan(&resolved); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if !resolved {
			t.Errorf("%s does not resolve in the stored payload %s", path, payload)
		}
	}
}
