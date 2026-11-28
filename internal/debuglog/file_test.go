package debuglog

import "strings"

// redactPathForTest stands in for config.RedactDisplayValue, which debuglog
// may not import: it hides any value carrying a test secret.
func redactPathForTest(value string) string {
	if strings.Contains(value, "secret") {
		return "[redacted]"
	}
	return value
}
