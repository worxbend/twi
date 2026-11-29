package automation

// RecordTypeDiagnostic is the type of a JSONL diagnostic. It is a wire
// string, so it never changes.
const RecordTypeDiagnostic = "diagnostic"

// Diagnostic is the published diagnostic record
// (docs/schemas/diagnostic-v1.schema.json). Data commands write it to stderr
// under --diagnostic-format jsonl.
type Diagnostic struct {
	SchemaVersion int    `json:"schema_version"`
	Type          string `json:"type"`
	Code          string `json:"code"`
	Message       string `json:"message"`
}
