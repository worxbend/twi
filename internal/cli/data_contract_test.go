package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation/schematest"
	"github.com/worxbend/twi/internal/cli/dataflags"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/history"
)

// The contract test below pins the diagnostic record that dataflags.Diagnostic
// emits. The automation package pins the tags of every published DTO, and
// schematest validates the fixtures and the JSONL these tests capture against
// docs/schemas.

const contractSchemaDir = "../../docs/schemas"

type contractSchema struct {
	Required   []string                   `json:"required"`
	Properties map[string]json.RawMessage `json:"properties"`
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
	dataflags.Diagnostic(&out, dataOptions{DiagnosticFormat: "jsonl"}, fixture.Code, errors.New(fixture.Message))
	if !contractJSONEqual(t, line, out.Bytes()) {
		t.Errorf("diagnostic output differs from fixture\nfixture: %s\nemitted: %s", bytes.TrimSpace(line), bytes.TrimSpace(out.Bytes()))
	}
	schematest.AssertJSONL(t, out.Bytes())
	var emitted map[string]any
	if err := json.Unmarshal(out.Bytes(), &emitted); err != nil {
		t.Fatal(err)
	}
	assertNamesMatchSchema(t, "diagnostic-v1.schema.json", "emitted diagnostic keys", slices.Sorted(maps.Keys(emitted)))
}

// A full store is reported as storage_full whatever code the caller chose,
// and the code appears once: the sentinel's text is prose, not the code.
func TestDataDiagnosticNamesStorageFullOnce(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	dataflags.Diagnostic(&out, dataOptions{}, "history_failed", fmt.Errorf("%w: SQLite write exhausted capacity", history.ErrStorageFull))
	if want := "storage_full: history storage full: SQLite write exhausted capacity\n"; out.String() != want {
		t.Fatalf("diagnostic = %q, want %q", out.String(), want)
	}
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

	for _, args := range [][]string{
		{"produce", "--help"}, {"consume", "--help"}, {"record", "--help"}, {"history", "--help"},
		{"history", "status", "--help"}, {"history", "prune", "--help"}, {"history", "upgrade", "--help"}, {"history", "search", "--help"},
		{"chat", "--help"}, {"config", "--help"}, {"config", "show", "--help"}, {"config", "path", "--help"}, {"doctor", "--help"},
		{"login", "--help"}, {"logout", "--help"}, {"setup", "--help"}, {"account", "--help"},
		{"profile", "--help"}, {"profile", "list", "--help"}, {"profile", "show", "--help"}, {"profile", "set", "--help"},
		{"version", "--help"}, {"completion", "--help"},
	} {
		var out, err bytes.Buffer
		if code := r.RunContext(context.Background(), args, &bytes.Buffer{}, &out, &err); code != 0 {
			t.Errorf("%v code=%d %s", args, code, err.String())
		}
		if strings.Contains(out.String()+err.String(), "panic") {
			t.Errorf("help panics for %v", args)
		}
		// Every help starts with the same header and names the command, never
		// with package flag's default "Usage of <name>:".
		help := out.String()
		lines := strings.SplitN(help, "\n", 3)
		head := strings.Join(lines[:min(2, len(lines))], "\n")
		command := "twi " + strings.Join(args[:len(args)-1], " ")
		if !strings.HasPrefix(help, "Usage:") || !strings.Contains(head, command) || strings.Contains(help, "Usage of") {
			t.Errorf("%v help starts %q; want a \"Usage:\" header naming %q", args, head, command)
		}
	}
}
func TestConsumeInvalid(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-t", "alpha", "--last", "0"}, {"-t", "alpha", "--source", "live", "--last", "1"}, {"-t", "alpha", "--follow", "--exit"}, {"-t", "alpha", "--since", "10m", "--last", "2"}, {"-t", "alpha", "--text-only"}, {"-t", "alpha", "--channels", "beta,"}, {"-t", "alpha", "extra"}, {"-t", "alpha", "--duration", "0"}} {
		_, e := parseConsume(args, &bytes.Buffer{}, &bytes.Buffer{})
		if e == nil || parse.Exit(e) != exitUsage {
			t.Errorf("%v accepted", args)
		}
	}
}
func TestRelativeTimeFixed(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	got, err := dataflags.ParseTime("10m", start)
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
	schematest.AssertJSONL(t, out.Bytes())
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
	schematest.AssertJSONL(t, out.Bytes())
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
	historyPath, _, _ := historyFixture(t, 1)
	for _, tt := range []struct {
		args  []string
		jsonl bool // the control run's stdout is JSONL records
	}{
		{[]string{"version"}, false},
		{[]string{"produce", "--dry-run", "-t", "alpha", "-m", "hello"}, true},
		{[]string{"produce", "--dry-run", "-t", "alpha", "-m", "hello", "--format", "text"}, false},
		{[]string{"history", "status", "--history", historyPath}, true},
		{[]string{"history", "status", "--history", historyPath, "--format", "text"}, false},
	} {
		args := tt.args
		var out, diagnostics bytes.Buffer
		if code := newTestRunner(t).RunContext(context.Background(), args, strings.NewReader(""), &out, &diagnostics); code != 0 || out.Len() == 0 {
			t.Fatal("control run failed", args, code, diagnostics.String())
		}
		if tt.jsonl {
			schematest.AssertJSONL(t, out.Bytes())
		}
		diagnostics.Reset()
		if code := newTestRunner(t).RunContext(context.Background(), args, strings.NewReader(""), halfCLIWriter{}, &diagnostics); code != 7 {
			t.Fatal(args, code, diagnostics.String())
		}
	}
}
