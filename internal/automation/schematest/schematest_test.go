package schematest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFixtures(t *testing.T) []byte {
	t.Helper()
	dir, err := schemaDir()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "fixtures.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// TestEveryFixtureValidates holds docs/schemas/fixtures.jsonl to the schemas
// it illustrates, moderation_action and message_deleted included.
func TestEveryFixtureValidates(t *testing.T) {
	t.Parallel()
	raw := readFixtures(t)
	AssertJSONL(t, raw)
	seen := map[string]bool{}
	for line := range bytes.Lines(raw) {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			t.Fatal(err)
		}
		seen[head.Type] = true
	}
	for _, want := range []string{
		"message", "moderation_action", "message_deleted", "send_result", "diagnostic", "history_status", "history_prune",
		"history_session", "history_backup",
	} {
		if !seen[want] {
			t.Errorf("fixtures.jsonl has no %q record to validate", want)
		}
	}
}

// fixtureRecord returns the fixture of recordType decoded into a map.
func fixtureRecord(t *testing.T, recordType string) map[string]any {
	t.Helper()
	for line := range bytes.Lines(readFixtures(t)) {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if record["type"] == recordType {
			return record
		}
	}
	t.Fatalf("fixtures.jsonl has no %q record", recordType)
	return nil
}

func TestValidateRejectsRecordsOutsideTheSchema(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		record string // fixture type the change applies to
		change func(map[string]any)
		want   string
	}{
		{"send_result status outside the enum", "send_result", func(r map[string]any) { r["status"] = "bogus" }, "status"},
		{"send_result without observed_at", "send_result", func(r map[string]any) { delete(r, "observed_at") }, "observed_at"},
		{"diagnostic with schema_version 2", "diagnostic", func(r map[string]any) { r["schema_version"] = 2 }, "schema_version"},
		{"message with a numeric id", "message", func(r map[string]any) { r["id"] = 7 }, "id"},
		{"message_deleted without a channel", "message_deleted", func(r map[string]any) { delete(r, "channel") }, "channel"},
		{"history_prune with a text record count", "history_prune", func(r map[string]any) { r["records"] = "ten" }, "records"},
		{"history_session origin outside the enum", "history_session", func(r map[string]any) { r["origin"] = "daemon" }, "origin"},
		{"history_backup without store_uuid", "history_backup", func(r map[string]any) { delete(r, "store_uuid") }, "store_uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			record := fixtureRecord(t, tt.record)
			tt.change(record)
			line, err := json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			err = Validate(line)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate(%s) = %v, want an error naming %q", line, err, tt.want)
			}
		})
	}
}

func TestValidateRejectsNonObjects(t *testing.T) {
	t.Parallel()
	for _, record := range []string{`[]`, `"message"`, `{"type":`} {
		if err := Validate([]byte(record)); err == nil {
			t.Errorf("Validate(%s) = nil, want an error", record)
		}
	}
}
