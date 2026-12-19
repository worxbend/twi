package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/worxbend/twi/internal/cli/dataflags"
)

// producerInputKeys are the exact key names of producer-input-v1
// (docs/schemas/producer-input-v1.schema.json), in schema order.
var producerInputKeys = []string{"channel", "text", "reply_to_message_id", "client_id", "action"}

// lenientKeys reports where raw, a JSONL record that already decoded, relies
// on encoding/json leniency that producer-input-v1 does not allow: a key that
// matches its field only when case is ignored (strings.EqualFold, the rule
// encoding/json follows), and a field given more than once, of which the last
// value is decoded. Each finding is one clause of the warning.
func lenientKeys(raw []byte) ([]string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, err
	}
	var findings, repeated []string
	keys, fields := map[string]bool{}, map[string]bool{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, _ := token.(string)
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		field := key
		if i := slices.IndexFunc(producerInputKeys, func(name string) bool { return strings.EqualFold(name, key) }); i >= 0 {
			field = producerInputKeys[i]
		}
		if key != field && !keys[key] {
			findings = append(findings, fmt.Sprintf("key %s matches %q only when case is ignored", strconv.QuoteToASCII(key), field))
		}
		if fields[field] && !slices.Contains(repeated, field) {
			repeated = append(repeated, field)
		}
		keys[key], fields[field] = true, true
	}
	for _, field := range repeated {
		findings = append(findings, fmt.Sprintf("field %q is given more than once and its last value is used", field))
	}
	return findings, nil
}

// warnLenientKeys writes one deprecated_input warning for a JSONL record
// that lenientKeys flags. The record is still sent as decoded, and the
// warning changes no exit status; a later minor release rejects such
// records.
func (b *produceBatch) warnLenientKeys(raw []byte) error {
	findings, err := lenientKeys(raw)
	if err != nil || len(findings) == 0 {
		return err
	}
	dataflags.Diagnostic(b.stderr, b.o.dataOptions, "deprecated_input",
		fmt.Errorf("input record %d: %s; a later minor release rejects such records", b.index, strings.Join(findings, "; ")))
	return nil
}
