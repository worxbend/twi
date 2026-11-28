package output

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// These tests pin history_status and history_prune, published in docs/schemas.
// The automation package pins message and send_result the same way.

const contractSchemaDir = "../../docs/schemas"

// statusFieldsMissingFromSchema is schema drift found by T-012 (TEST-014):
// HistoryStatusV1 emits these fields, but history-status-v1.schema.json does
// not declare them. Remove an entry in the behavior task that publishes the
// field.
var statusFieldsMissingFromSchema = []string{"captures_truncated", "gaps_truncated"}

type contractSchema struct {
	Required   []string                   `json:"required"`
	Properties map[string]json.RawMessage `json:"properties"`
}

func TestContractStatusTagsMatchSchema(t *testing.T) {
	assertContractTags(t, reflect.TypeFor[HistoryStatusV1](), "history-status-v1.schema.json", statusFieldsMissingFromSchema)
}

func TestContractPruneResultTagsMatchSchema(t *testing.T) {
	assertContractTags(t, reflect.TypeFor[HistoryPruneV1](), "history-prune-v1.schema.json", nil)
}

func TestContractFixturesDecodeStrictly(t *testing.T) {
	tests := []struct {
		recordType string
		dto        any
	}{
		{"history_status", &HistoryStatusV1{}},
		{"history_prune", &HistoryPruneV1{}},
	}
	for _, tt := range tests {
		t.Run(tt.recordType, func(t *testing.T) {
			line := contractFixture(t, tt.recordType)
			decoder := json.NewDecoder(bytes.NewReader(line))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(tt.dto); err != nil {
				t.Fatalf("strict decode %s: %v", line, err)
			}
			encoded, err := json.Marshal(tt.dto)
			if err != nil {
				t.Fatal(err)
			}
			if !contractJSONEqual(t, line, encoded) {
				t.Errorf("round trip changed the record\nfixture: %s\nencoded: %s", bytes.TrimSpace(line), encoded)
			}
		})
	}
}

// assertContractTags compares json tags with schema properties both ways and
// checks that no required property is tagged omitempty.
func assertContractTags(t *testing.T, goType reflect.Type, schemaName string, undeclared []string) {
	t.Helper()
	schema := loadContractSchema(t, schemaName)
	tags := contractJSONTags(goType)
	for name := range tags {
		_, declared := schema.Properties[name]
		switch allowed := slices.Contains(undeclared, name); {
		case declared && allowed:
			t.Errorf("%s: schema now declares it; remove it from the drift allowlist", name)
		case !declared && !allowed:
			t.Errorf("%s: %s emits it, %s does not declare it", name, goType.Name(), schemaName)
		}
	}
	for name := range schema.Properties {
		if _, ok := tags[name]; !ok {
			t.Errorf("%s: %s declares it, %s has no such json field", name, schemaName, goType.Name())
		}
	}
	for _, name := range schema.Required {
		if omitEmpty, ok := tags[name]; ok && omitEmpty {
			t.Errorf("%s: %s requires it, but the tag has omitempty", name, schemaName)
		}
	}
	for _, name := range undeclared {
		if _, ok := tags[name]; !ok {
			t.Errorf("drift allowlist names %q, but %s has no such json field", name, goType.Name())
		}
	}
}

func loadContractSchema(t *testing.T, name string) contractSchema {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contractSchemaDir, name))
	if err != nil {
		t.Fatal(err)
	}
	var schema contractSchema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return schema
}

// contractJSONTags maps each encoding/json field name of a flat struct to
// whether its tag has omitempty. Embedded structs are not flattened; the
// history DTOs embed none.
func contractJSONTags(goType reflect.Type) map[string]bool {
	tags := map[string]bool{}
	for field := range goType.Fields() {
		if !field.IsExported() {
			continue
		}
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "-" && options == "" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		tags[name] = slices.Contains(strings.Split(options, ","), "omitempty")
	}
	return tags
}

func contractFixture(t *testing.T, recordType string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contractSchemaDir, "fixtures.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range bytes.Lines(raw) {
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			t.Fatalf("fixture line %q: %v", line, err)
		}
		if head.Type == recordType {
			return line
		}
	}
	t.Fatalf("fixtures.jsonl has no %q record", recordType)
	return nil
}

func contractJSONEqual(t *testing.T, left, right []byte) bool {
	t.Helper()
	var leftValue, rightValue any
	if err := json.Unmarshal(left, &leftValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(right, &rightValue); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(leftValue, rightValue)
}
