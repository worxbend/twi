package automation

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

// These tests pin the published automation contract in docs/schemas. The
// schemas and fixtures are consumed by external tools, so a renamed or dropped
// json tag must fail here before it ships.

const schemaDir = "../../docs/schemas"

// recordFieldsMissingFromEventSchema is schema drift found by T-012 (TEST-014):
// Record emits these fields, but event-v1.schema.json does not declare them.
// Remove an entry in the behavior task that publishes the field in the schema.
var recordFieldsMissingFromEventSchema = []string{
	"delivery_id",
	"fragments",
	"reason",
	"source_channel",
	"source_message_id",
	"target_message_id",
	"target_user_id",
}

type jsonSchema struct {
	Required   []string              `json:"required"`
	Properties map[string]jsonSchema `json:"properties"`
	Items      *jsonSchema           `json:"items"`
}

type jsonField struct {
	omitEmpty bool
	goType    reflect.Type
}

func TestContractFixturesDecodeStrictly(t *testing.T) {
	seen := map[string]bool{}
	for line := range bytes.Lines(readFixtures(t)) {
		var head struct {
			SchemaVersion int    `json:"schema_version"`
			Type          string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			t.Fatalf("fixture line %q: %v", line, err)
		}
		if head.SchemaVersion != 1 {
			t.Errorf("%s fixture: schema_version = %d, want 1", head.Type, head.SchemaVersion)
		}
		seen[head.Type] = true
		switch head.Type {
		case "message":
			assertStrictRoundTrip(t, line, &Record{})
		case "send_result":
			assertStrictRoundTrip(t, line, &SendResult{})
		case "diagnostic", "history_status", "history_prune":
			// Their DTOs live in internal/cli and internal/history, whose
			// contract tests decode these lines.
		default:
			t.Errorf("fixture type %q has no contract test", head.Type)
		}
	}
	for _, want := range []string{"message", "send_result"} {
		if !seen[want] {
			t.Errorf("fixtures.jsonl has no %q record", want)
		}
	}
}

func TestContractRecordTagsMatchEventSchema(t *testing.T) {
	schema := loadSchema(t, "event-v1.schema.json")
	recordType := reflect.TypeFor[Record]()
	assertTagsMatchSchema(t, "", recordType, schema, recordFieldsMissingFromEventSchema)
	assertAllowlistCurrent(t, recordType, recordFieldsMissingFromEventSchema)
}

func TestContractSendResultTagsMatchSendResultSchema(t *testing.T) {
	assertTagsMatchSchema(t, "", reflect.TypeFor[SendResult](), loadSchema(t, "send-result-v1.schema.json"), nil)
}

func readFixtures(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(schemaDir, "fixtures.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(raw, []byte("\n")) {
		t.Error("fixtures.jsonl: last record does not end with LF")
	}
	return raw
}

func loadSchema(t *testing.T, name string) jsonSchema {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(schemaDir, name))
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonSchema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return schema
}

// assertStrictRoundTrip proves the fixture holds no field the DTO lacks and
// that re-encoding the DTO reproduces the fixture's keys and values.
func assertStrictRoundTrip(t *testing.T, line []byte, dto any) {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dto); err != nil {
		t.Errorf("strict decode %s: %v", line, err)
		return
	}
	encoded, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal(line, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("round trip changed the record\nfixture: %s\nencoded: %s", bytes.TrimSpace(line), encoded)
	}
}

// assertTagsMatchSchema compares json tags with schema properties both ways,
// recursing into nested objects the schema describes. undeclared names
// top-level fields the schema is known to omit.
func assertTagsMatchSchema(t *testing.T, prefix string, goType reflect.Type, schema jsonSchema, undeclared []string) {
	t.Helper()
	fields := jsonFields(goType)
	for name, field := range fields {
		path := prefix + name
		property, declared := schema.Properties[name]
		switch {
		case declared && slices.Contains(undeclared, name):
			t.Errorf("%s: schema now declares it; remove it from the drift allowlist", path)
		case !declared && !slices.Contains(undeclared, name):
			t.Errorf("%s: %s emits it, schema does not declare it", path, goType.Name())
		case declared:
			assertNestedTagsMatchSchema(t, path, field.goType, property)
		}
	}
	for name := range schema.Properties {
		if _, ok := fields[name]; !ok {
			t.Errorf("%s: schema declares it, %s has no such json field", prefix+name, goType.Name())
		}
	}
	for _, name := range schema.Required {
		if field, ok := fields[name]; ok && field.omitEmpty {
			t.Errorf("%s: schema requires it, but the tag has omitempty", prefix+name)
		}
	}
}

func assertNestedTagsMatchSchema(t *testing.T, path string, goType reflect.Type, property jsonSchema) {
	t.Helper()
	goType = derefType(goType)
	if goType.Kind() == reflect.Slice && property.Items != nil {
		goType, property = derefType(goType.Elem()), *property.Items
	}
	if goType.Kind() == reflect.Struct && property.Properties != nil {
		assertTagsMatchSchema(t, path+".", goType, property, nil)
	}
}

func assertAllowlistCurrent(t *testing.T, goType reflect.Type, undeclared []string) {
	t.Helper()
	fields := jsonFields(goType)
	for _, name := range undeclared {
		if _, ok := fields[name]; !ok {
			t.Errorf("drift allowlist names %q, but %s has no such json field", name, goType.Name())
		}
	}
}

// jsonFields mirrors encoding/json naming for the flat structs used here:
// exported fields, tag name or Go name, "-" skipped. Embedded structs are not
// flattened; none of the published DTOs embed one.
func jsonFields(goType reflect.Type) map[string]jsonField {
	fields := map[string]jsonField{}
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
		fields[name] = jsonField{omitEmpty: slices.Contains(strings.Split(options, ","), "omitempty"), goType: field.Type}
	}
	return fields
}

func derefType(goType reflect.Type) reflect.Type {
	for goType.Kind() == reflect.Pointer {
		goType = goType.Elem()
	}
	return goType
}
