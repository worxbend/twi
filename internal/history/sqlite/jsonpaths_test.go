package sqlite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

// pathLiteral matches a payload JSON path spelled in Go source.
var pathLiteral = regexp.MustCompile(`"\$\.[a-z_.]+"`)

// storedPayloadJSONPaths returns every path jsonpaths.go names. Together with
// TestPayloadPathsAreNamed it covers every path history SQL uses.
func storedPayloadJSONPaths(t *testing.T) []string {
	t.Helper()
	source, err := os.ReadFile("jsonpaths.go")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, quoted := range pathLiteral.FindAll(source, -1) {
		paths = append(paths, strings.Trim(string(quoted), `"`))
	}
	if len(paths) == 0 {
		t.Fatal("jsonpaths.go names no payload path")
	}
	return paths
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
	for _, path := range storedPayloadJSONPaths(t) {
		var resolved bool
		if err := db.QueryRow("SELECT json_extract(?,?) IS NOT NULL", string(payload), path).Scan(&resolved); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if !resolved {
			t.Errorf("%s does not resolve in the stored payload %s", path, payload)
		}
	}
}

// TestPayloadPathsAreNamed keeps every payload path in jsonpaths.go, so the
// pin above covers each path history SQL uses.
func TestPayloadPathsAreNamed(t *testing.T) {
	spelled := regexp.MustCompile(`['"]\$\.`)
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range sources {
		if strings.HasSuffix(path, "_test.go") || path == "jsonpaths.go" {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if spelled.Match(content) {
			t.Errorf("%s spells a payload JSON path; name it in jsonpaths.go", path)
		}
	}
}

// TestRedactionJSONSetMatchesRedact links the two copies of the redaction
// rule (DATA-008): the SQL that marks a stored row deleted and blanks its
// reply preview clears exactly the fields Redact clears in Go.
func TestRedactionJSONSetMatchesRedact(t *testing.T) {
	record := populatedRecord()
	payload, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := fixture(t).db.QueryRow("SELECT "+markDeletedJSON(blankReplyTextJSON("?")), string(payload)).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	var got automation.Record
	if err := json.Unmarshal([]byte(stored), &got); err != nil {
		t.Fatal(err)
	}
	want := record
	history.Redact(&want)
	want.Deleted = true
	if canonicalJSON(t, got) != canonicalJSON(t, want) {
		t.Fatalf("SQL redaction and Redact differ\nsql:  %s\ngo:   %s", canonicalJSON(t, got), canonicalJSON(t, want))
	}
}
