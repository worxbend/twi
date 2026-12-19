package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/automation/schematest"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/producer"
)

// deprecatedSuffix ends every deprecated_input warning.
const deprecatedSuffix = "; a later minor release rejects such records"

// lenientKeyCases are JSONL records sent to #alpha: the text and reply each
// one sends, and the deprecated_input warning it gets ("" for none).
var lenientKeyCases = []struct {
	name, record, text, reply, warning string
}{
	{name: "canonical", record: `{"channel":"alpha","text":"hi","reply_to_message_id":"parent","client_id":"job-1"}`, text: "hi", reply: "parent"},
	{name: "escaped canonical key", record: `{"te\u0078t":"hi"}`, text: "hi"},
	{name: "case", record: `{"TEXT":"hi","Channel":"alpha"}`, text: "hi",
		warning: `input record 1: key "TEXT" matches "text" only when case is ignored; key "Channel" matches "channel" only when case is ignored`},
	{name: "unicode case fold", record: "{\"text\":\"hi\",\"reply_to_me\u017f\u017fage_id\":\"parent\"}", text: "hi", reply: "parent",
		warning: `input record 1: key "reply_to_me\u017f\u017fage_id" matches "reply_to_message_id" only when case is ignored`},
	{name: "duplicate", record: `{"text":"a","text":"b","text":"c"}`, text: "c",
		warning: `input record 1: field "text" is given more than once`},
	{name: "duplicate trailing null", record: `{"text":"a","text":null}`, text: "a",
		warning: `input record 1: field "text" is given more than once`},
	{name: "duplicate in another case", record: `{"text":"a","TEXT":"b"}`, text: "b",
		warning: `input record 1: key "TEXT" matches "text" only when case is ignored; field "text" is given more than once`},
	{name: "repeated folded key", record: `{"TEXT":"a","Channel":"alpha","TEXT":"b"}`, text: "b",
		warning: `input record 1: key "TEXT" matches "text" only when case is ignored; key "Channel" matches "channel" only when case is ignored; field "text" is given more than once`},
}

// recordingProduceRunner is a runner with saved-looking credentials whose
// delivery appends every request to sent and acknowledges it, except the
// text "drop", which Twitch rejects.
func recordingProduceRunner(t *testing.T, sent *[]producer.Request) *runner {
	t.Helper()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=fake-client", "TWI_TWITCH_OAUTH_TOKEN=fake-token")
	r.openDelivery = func(context.Context, config.Config, credentials.Resolution, DeliverySettings) (*producer.Service, error) {
		return producer.New(producer.Config{LookupTimeout: 30 * time.Second, RefreshTimeout: 15 * time.Second, Auth: transportAuth{},
			Resolver: resolveFunc(func(context.Context, string) (string, error) { return "room", nil }),
			Quota:    permitFunc(func(context.Context, string, string, producer.Role) error { return nil }),
			Sender: sendFunc(func(_ context.Context, request producer.Request) (producer.Acknowledgement, error) {
				*sent = append(*sent, request)
				if request.Text == "drop" {
					return producer.Acknowledgement{DropReason: &automation.DropReason{Code: "msg_rejected", Message: "rejected"}}, nil
				}
				return producer.Acknowledgement{MessageID: "m1", Sent: true}, nil
			})})
	}
	return r
}

// A JSONL key in another case than its field's name, or a field given more
// than once, gets one deprecated_input warning per record, as text or as a
// schema-valid JSONL diagnostic, and still sends what encoding/json decoded:
// the folded key's value, or the last non-null duplicate. Canonical records,
// escaped key names included, get no warning.
func TestProduceWarnsOnLenientJSONLKeys(t *testing.T) {
	t.Parallel()
	for _, tt := range lenientKeyCases {
		for _, format := range []string{"text", "jsonl"} {
			t.Run(tt.name+"/"+format, func(t *testing.T) {
				t.Parallel()
				var sent []producer.Request
				run := runCLIWithInput(t, recordingProduceRunner(t, &sent), tt.record+"\n", "produce", "-t", "alpha", "--input-format", "jsonl", "--diagnostic-format", format)

				if run.code != int(exitOK) || len(sent) != 1 || sent[0].Text != tt.text || sent[0].Reply != tt.reply || sent[0].Channel.String() != "alpha" {
					t.Fatalf("exit %d, sent %+v; want exit 0 and one send of %q (reply %q) to alpha; stderr %s", run.code, sent, tt.text, tt.reply, run.stderr)
				}
				assertReceiptStatuses(t, run.stdout, []string{"sent"})
				assertDeprecatedInput(t, format, run.stderr, tt.warning)
			})
		}
	}
}

// assertDeprecatedInput checks that stderr holds exactly the deprecated_input
// warning want in format, or nothing when want is "".
func assertDeprecatedInput(t *testing.T, format, stderr, want string) {
	t.Helper()
	switch {
	case want == "":
		if stderr != "" {
			t.Fatalf("stderr %q, want none", stderr)
		}
	case format == "text":
		if line := "deprecated_input: " + want + deprecatedSuffix + "\n"; stderr != line {
			t.Fatalf("stderr %q, want %q", stderr, line)
		}
	default:
		schematest.AssertJSONL(t, []byte(stderr))
		var diagnostic automation.Diagnostic
		if err := json.Unmarshal([]byte(stderr), &diagnostic); err != nil || strings.Count(stderr, "\n") != 1 {
			t.Fatalf("stderr %q, want one JSONL diagnostic (%v)", stderr, err)
		}
		if diagnostic.Code != "deprecated_input" || diagnostic.Message != want+deprecatedSuffix {
			t.Fatalf("diagnostic %+v, want deprecated_input %q", diagnostic, want+deprecatedSuffix)
		}
	}
}

// The warning changes no exit status and no receipt: an otherwise invalid
// record is still invalid without a warning, and a rejected, mixed,
// dry-run or --quiet batch exits as it did, with each lenient record warned.
// Lines input is text, never keys.
func TestProduceLenientKeysKeepExitStatuses(t *testing.T) {
	t.Parallel()
	caseWarning := func(index string) string {
		return "deprecated_input: input record " + index + `: key "TEXT" matches "text" only when case is ignored` + deprecatedSuffix + "\n"
	}
	for _, tt := range []struct {
		name, stdin, stderr string
		args, sent, status  []string
		code                exitCode
	}{
		{name: "invalid stays invalid", stdin: `{"TEXT":""}` + "\n", status: []string{"invalid"}, code: exitUsage},
		{name: "rejected last duplicate", stdin: `{"text":"ok","text":"drop"}` + "\n", sent: []string{"drop"}, status: []string{"rejected"}, code: exitRejected,
			stderr: `deprecated_input: input record 1: field "text" is given more than once` + deprecatedSuffix + "\n"},
		{name: "mixed batch", args: []string{"--on-error", "continue"}, stdin: `{"text":"drop"}` + "\n" + `{"TEXT":"ok"}` + "\n", sent: []string{"drop", "ok"}, status: []string{"rejected", "sent"}, code: exitPartialBatch, stderr: caseWarning("2")},
		{name: "dry run", args: []string{"--dry-run"}, stdin: `{"TEXT":"ok"}` + "\n", status: []string{"validated"}, code: exitOK, stderr: caseWarning("1")},
		{name: "quiet keeps the warning", args: []string{"-q"}, stdin: `{"TEXT":"ok"}` + "\n", sent: []string{"ok"}, status: []string{"sent"}, code: exitOK, stderr: caseWarning("1")},
		{name: "lines input is text", args: []string{"--input-format", "lines"}, stdin: `{"TEXT":"ok"}` + "\n", sent: []string{`{"TEXT":"ok"}`}, status: []string{"sent"}, code: exitOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var sent []producer.Request
			args := append([]string{"produce", "-t", "alpha", "--input-format", "jsonl"}, tt.args...)
			run := runCLIWithInput(t, recordingProduceRunner(t, &sent), tt.stdin, args...)

			if run.code != int(tt.code) || run.stderr != tt.stderr || len(sent) != len(tt.sent) {
				t.Fatalf("exit %d, stderr %q, sent %+v; want exit %d, stderr %q, sent %q", run.code, run.stderr, sent, tt.code, tt.stderr, tt.sent)
			}
			for i, request := range sent {
				if request.Text != tt.sent[i] {
					t.Errorf("send %d text %q, want %q", i+1, request.Text, tt.sent[i])
				}
			}
			assertReceiptStatuses(t, run.stdout, tt.status)
		})
	}
}

// assertReceiptStatuses checks that stdout holds one schema-valid receipt per
// status, in order.
func assertReceiptStatuses(t *testing.T, stdout string, want []string) {
	t.Helper()
	schematest.AssertJSONL(t, []byte(stdout))
	decoder := json.NewDecoder(strings.NewReader(stdout))
	for i, status := range want {
		var receipt automation.SendResult
		if err := decoder.Decode(&receipt); err != nil || receipt.Status != status || receipt.InputIndex != i+1 {
			t.Fatalf("receipt %d = %+v (%v), want status %q; stdout %s", i+1, receipt, err, status, stdout)
		}
	}
	if decoder.More() {
		t.Fatalf("stdout has more than %d receipts: %s", len(want), stdout)
	}
}

// producerInputKeys names exactly the properties of producer-input-v1.
func TestProducerInputKeysMatchSchema(t *testing.T) {
	t.Parallel()
	assertNamesMatchSchema(t, "producer-input-v1.schema.json", "producerInputKeys", producerInputKeys)
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(automation.ProducerInput{Channel: "c", Text: "t", Reply: "r", ClientID: "i", Action: true}); err != nil {
		t.Fatal(err)
	}
	findings, err := lenientKeys(buf.Bytes())
	if err != nil || len(findings) != 0 {
		t.Fatalf("lenientKeys(every canonical key) = %q, %v; want none", findings, err)
	}
}
