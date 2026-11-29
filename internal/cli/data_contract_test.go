package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The contract tests below pin producer input and diagnostic records,
// published in docs/schemas. The automation and history packages pin the
// other record types the same way.

const contractSchemaDir = "../../docs/schemas"

type contractSchema struct {
	Required   []string                   `json:"required"`
	Properties map[string]json.RawMessage `json:"properties"`
}

func TestContractProducerInputTagsMatchSchema(t *testing.T) {
	t.Parallel()
	assertNamesMatchSchema(t, "producer-input-v1.schema.json", "producerInput json tags", contractJSONNames(reflect.TypeFor[producerInput]()))
}

func TestContractDiagnosticMatchesSchemaAndFixture(t *testing.T) {
	t.Parallel()
	line := contractFixture(t, "diagnostic")
	var fixture struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(line, &fixture); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	dataDiagnostic(&out, dataOptions{diagnosticFormat: "jsonl"}, fixture.Code, errors.New(fixture.Message))
	if !contractJSONEqual(t, line, out.Bytes()) {
		t.Errorf("diagnostic output differs from fixture\nfixture: %s\nemitted: %s", bytes.TrimSpace(line), bytes.TrimSpace(out.Bytes()))
	}
	var emitted map[string]any
	if err := json.Unmarshal(out.Bytes(), &emitted); err != nil {
		t.Fatal(err)
	}
	assertNamesMatchSchema(t, "diagnostic-v1.schema.json", "emitted diagnostic keys", slices.Sorted(maps.Keys(emitted)))
}

// assertNamesMatchSchema compares field names with the schema's properties
// both ways and checks that every required property is among them.
func assertNamesMatchSchema(t *testing.T, schemaName, source string, names []string) {
	t.Helper()
	schema := loadContractSchema(t, schemaName)
	for _, name := range names {
		if _, declared := schema.Properties[name]; !declared {
			t.Errorf("%s: in %s, %s does not declare it", name, source, schemaName)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(schema.Properties)) {
		if !slices.Contains(names, name) {
			t.Errorf("%s: %s declares it, missing from %s", name, schemaName, source)
		}
	}
	for _, name := range schema.Required {
		if !slices.Contains(names, name) {
			t.Errorf("%s: %s requires it, missing from %s", name, schemaName, source)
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

// contractJSONNames lists the encoding/json field names of a flat struct.
// Embedded structs are not flattened; the producer input DTO embeds none.
func contractJSONNames(goType reflect.Type) []string {
	var names []string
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
		names = append(names, name)
	}
	return names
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

func TestDataUsageBeforeCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	for _, args := range [][]string{{"produce", "--help"}, {"consume", "--help"}, {"record", "--help"}, {"history", "--help"}, {"chat", "--help"}, {"config", "--help"}, {"config", "show", "--help"}, {"doctor", "--help"}, {"login", "--help"}, {"setup", "--help"}, {"profile", "--help"}, {"version", "--help"}, {"completion", "--help"}} {
		var out, err bytes.Buffer
		if code := r.RunContext(context.Background(), args, &bytes.Buffer{}, &out, &err); code != 0 {
			t.Errorf("%v code=%d %s", args, code, err.String())
		}
		if strings.Contains(out.String()+err.String(), "panic") {
			t.Errorf("help panics for %v", args)
		}
	}
}
func TestConsumeInvalid(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-t", "alpha", "--last", "0"}, {"-t", "alpha", "--source", "live", "--last", "1"}, {"-t", "alpha", "--follow", "--exit"}, {"-t", "alpha", "--since", "10m", "--last", "2"}, {"-t", "alpha", "--text-only"}, {"-t", "alpha", "--channels", "beta,"}, {"-t", "alpha", "extra"}, {"-t", "alpha", "--duration", "0"}} {
		_, e := parseConsume(args, &bytes.Buffer{}, &bytes.Buffer{})
		if e == nil || parseExit(e) != exitUsage {
			t.Errorf("%v accepted", args)
		}
	}
}
func TestRelativeTimeFixed(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	got, err := parseDataTime("10m", start)
	if err != nil || !got.Equal(start.Add(-10*time.Minute)) {
		t.Fatal(got, err)
	}
}
func TestRootAliasesConflict(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	var out, err bytes.Buffer
	if code := r.RunContext(context.Background(), []string{"-P", "-C"}, &bytes.Buffer{}, &out, &err); code != 2 {
		t.Fatal(code)
	}
}
func TestAliasTextIsPayload(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	var out, err bytes.Buffer
	if code := r.RunContext(context.Background(), []string{"produce", "-t", "alpha", "-m", "-C", "--dry-run"}, &bytes.Buffer{}, &out, &err); code != 0 {
		t.Fatalf("message alias text rejected code %d: %s", code, err.String())
	}
}
func TestChannelOccurrenceOrder(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	var out, diagnostics bytes.Buffer
	if code := r.runProduce(context.Background(), invocation{args: []string{"--channels", "alpha,beta", "-t", "gamma", "-t", "alpha", "--broadcast", "--dry-run", "-m", "hello"}, stdin: &bytes.Buffer{}, stdout: &out, stderr: &diagnostics}); code != 0 {
		t.Fatal(code, diagnostics.String())
	}
	value := out.String()
	if !(strings.Index(value, `"login":"alpha"`) < strings.Index(value, `"login":"beta"`) && strings.Index(value, `"login":"beta"`) < strings.Index(value, `"login":"gamma"`)) {
		t.Fatal(value)
	}
}
func TestLegacyCommandOutputFailure(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	var diagnostics bytes.Buffer
	if code := r.RunContext(context.Background(), []string{"version"}, &bytes.Buffer{}, shortCLIWriter{}, &diagnostics); code != 7 {
		t.Fatal(code)
	}
}

type shortCLIWriter struct{}

func (shortCLIWriter) Write(p []byte) (int, error) { return 0, io.ErrClosedPipe }

// halfCLIWriter accepts half of every write and reports no error, which the
// io.Writer contract forbids. Every command must treat it as an output failure.
type halfCLIWriter struct{}

func (halfCLIWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestShortWriteFailsCommandOutput(t *testing.T) {
	t.Parallel()
	historyPath, _ := pinnedHistoryStore(t)
	for _, args := range [][]string{
		{"version"},
		{"produce", "--dry-run", "-t", "alpha", "-m", "hello"},
		{"produce", "--dry-run", "-t", "alpha", "-m", "hello", "--format", "text"},
		{"history", "status", "--history", historyPath},
		{"history", "status", "--history", historyPath, "--format", "text"},
	} {
		var out, diagnostics bytes.Buffer
		if code := newTestRunner(t).RunContext(context.Background(), args, strings.NewReader(""), &out, &diagnostics); code != 0 || out.Len() == 0 {
			t.Fatal("control run failed", args, code, diagnostics.String())
		}
		diagnostics.Reset()
		if code := newTestRunner(t).RunContext(context.Background(), args, strings.NewReader(""), halfCLIWriter{}, &diagnostics); code != 7 {
			t.Fatal(args, code, diagnostics.String())
		}
	}
}
