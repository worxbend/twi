// Package schematest validates JSON records against the published automation
// schemas in docs/schemas, with github.com/google/jsonschema-go. Every
// docs/schemas/*.schema.json file is compiled once per test binary, so a
// schema that does not compile fails every test that validates a record.
//
// It is test support: only _test.go files import it (ARCH-021). It imports no
// module package, so the automation package's own tests can use it.
package schematest

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
)

// eventSchema describes every record whose type recordSchemas does not name:
// message, moderation_action, message_deleted and the other event types,
// which event-v1.schema.json allows as any string.
const eventSchema = "event-v1.schema.json"

// recordSchemas names the schema of each record type that is not an event.
var recordSchemas = map[string]string{
	"send_result":     "send-result-v1.schema.json",
	"diagnostic":      "diagnostic-v1.schema.json",
	"history_status":  "history-status-v1.schema.json",
	"history_prune":   "history-prune-v1.schema.json",
	"history_session": "history-session-v1.schema.json",
	"history_backup":  "history-backup-v1.schema.json",
}

// compiled holds every schema in docs/schemas, keyed by file name.
var compiled = sync.OnceValues(compileSchemas)

func compileSchemas() (map[string]*jsonschema.Resolved, error) {
	dir, err := schemaDir()
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no *.schema.json files in %s", dir)
	}
	schemas := make(map[string]*jsonschema.Resolved, len(paths))
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal(raw, &schema); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
		}
		schemas[filepath.Base(path)] = resolved
	}
	return schemas, nil
}

// schemaDir finds docs/schemas from the working directory, which go test
// sets to the package under test, by walking up to the module root.
func schemaDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "docs", "schemas"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod above the working directory")
		}
		dir = parent
	}
}

// Validate checks one JSON record against the schema its "type" member
// names. A record that is not a JSON object fails.
func Validate(record []byte) error {
	schemas, err := compiled()
	if err != nil {
		return fmt.Errorf("compile docs/schemas: %w", err)
	}
	var instance any
	if err := json.Unmarshal(record, &instance); err != nil {
		return fmt.Errorf("record is not JSON: %w", err)
	}
	object, ok := instance.(map[string]any)
	if !ok {
		return errors.New("record is not a JSON object")
	}
	kind, _ := object["type"].(string)
	name := cmp.Or(recordSchemas[kind], eventSchema)
	schema, ok := schemas[name]
	if !ok {
		return fmt.Errorf("%q record: docs/schemas has no %s", kind, name)
	}
	if err := schema.Validate(object); err != nil {
		return fmt.Errorf("%q record does not match %s: %w", kind, name, err)
	}
	return nil
}

// AssertJSONL fails tb unless out is one or more LF-terminated records that
// each pass Validate.
func AssertJSONL(tb testing.TB, out []byte) {
	tb.Helper()
	if len(out) == 0 {
		tb.Error("no JSONL record to validate")
		return
	}
	if !bytes.HasSuffix(out, []byte("\n")) {
		tb.Error("the last JSONL record does not end with LF")
	}
	for line := range bytes.Lines(out) {
		if err := Validate(line); err != nil {
			tb.Errorf("%v\nrecord: %s", err, bytes.TrimSpace(line))
		}
	}
}
