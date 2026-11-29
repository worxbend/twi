package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// SelectionFingerprint identifies what a cursor file selects: the channels,
// in any order, the time field and the event filter. A cursor file resumes
// only the selection it was written for (ADR 0008). The JSON shape hashed
// here is part of every existing cursor file; changing it expires them all.
func SelectionFingerprint(channels []string, timeField, events string) string {
	sorted := append([]string(nil), channels...)
	sort.Strings(sorted)
	// Marshal cannot fail on strings and string slices.
	b, _ := json.Marshal(struct {
		Channels          []string
		TimeField, Events string
	}{sorted, timeField, events})
	hash := sha256.Sum256(b)
	return hex.EncodeToString(hash[:])
}

// SelectorKey records the initial selectors of a cursor file: a resumed run
// that names selectors must name the same ones. Its JSON shape is part of
// every existing cursor file.
func SelectorKey(since, until, offset string, last int) string {
	// Marshal cannot fail on strings and an int.
	b, _ := json.Marshal(struct {
		Since, Until, Offset string
		Last                 int
	}{since, until, offset, last})
	return string(b)
}
