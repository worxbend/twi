package history

import "strings"

// Paths into the stored payload. History stores the JSON of automation.Record
// (ADR 0011), so each path follows a public JSON tag: renaming a tag is a
// history storage change (ADR 0007). History SQL names payload fields only
// through these constants; TestStoredPayloadJSONPathsExist pins them.
const (
	pathText             = "$.text"
	pathFragments        = "$.fragments"
	pathSystemText       = "$.system_text"
	pathNoticeParameters = "$.notice_parameters"
	pathDeleted          = "$.deleted"
	pathReason           = "$.reason"
	pathTargetUserID     = "$.target_user_id"
	pathAuthorID         = "$.author.id"
	pathAuthorLogin      = "$.author.login"
	pathReply            = "$.reply"
	pathReplyParentID    = "$.reply.parent_id"
	pathReplyText        = "$.reply.text"
)

// sqlPath is path as an SQL string literal. The paths above hold no quote.
func sqlPath(path string) string { return "'" + path + "'" }

// jsonExtract is the value at path in the payload JSON column.
func jsonExtract(payload, path string) string {
	return "json_extract(" + payload + "," + sqlPath(path) + ")"
}

// hasReplyObject tests whether payload holds a reply object, not a null reply.
func hasReplyObject(payload string) string {
	return "json_type(" + payload + "," + sqlPath(pathReply) + ")='object'"
}

// Payload fields of the events row a statement reads or updates unaliased.
var (
	payloadAuthorID     = jsonExtract("payload", pathAuthorID)
	payloadAuthorLogin  = jsonExtract("payload", pathAuthorLogin)
	payloadTargetUserID = jsonExtract("payload", pathTargetUserID)
	payloadReplyText    = jsonExtract("payload", pathReplyText)
)

// redactedFields are the payload fields a removed record loses, with the SQL
// value each is blanked to. redact clears the same fields in Go;
// TestRedactionJSONSetMatchesRedact keeps the two in step.
var redactedFields = []struct{ path, sqlValue string }{
	{pathText, "''"},
	{pathFragments, "json('null')"},
	{pathSystemText, "''"},
	{pathNoticeParameters, "json('null')"},
}

// redactionJSONSet is the json_set path and value list that blanks
// redactedFields.
func redactionJSONSet() string {
	pairs := make([]string, 0, 2*len(redactedFields))
	for _, field := range redactedFields {
		pairs = append(pairs, sqlPath(field.path), field.sqlValue)
	}
	return strings.Join(pairs, ",")
}

// markDeletedJSON is payload flagged deleted with redactedFields blanked.
func markDeletedJSON(payload string) string {
	return "json_set(" + payload + "," + sqlPath(pathDeleted) + ",json('true')," + redactionJSONSet() + ")"
}

// blankReplyTextJSON is payload with its reply preview blanked.
func blankReplyTextJSON(payload string) string {
	return "json_set(" + payload + "," + sqlPath(pathReplyText) + ",'')"
}
