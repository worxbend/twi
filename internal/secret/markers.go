package secret

import (
	"strings"

	"github.com/worxbend/twi/internal/textsafe"
)

// credentialKeys is the one list of credential key names twi recognises in
// text, in every spelling the Redactor matches. The Redactor's key pattern
// and both ContainsCredentialMarker modes are built from it, so a key added
// here reaches every redaction surface at once (SEC-016).
var credentialKeys = []string{
	"access_token", "access-token",
	"oauth_token", "oauth-token",
	"refresh_token", "refresh-token",
	"client_secret", "client-secret",
	"authorization_code", "device_code", "code_verifier", "code_challenge",
	"state", "code",
}

// isWordKey reports whether key is also an ordinary English word. Such keys
// count only next to a separator: alone they are prose ("connection state").
func isWordKey(key string) bool {
	return key == "state" || key == "code"
}

// MarkerMode selects how much of a credential ContainsCredentialMarker needs
// to see. The two modes stay distinct on purpose: each is tuned to a
// different input, and folding them into one would silently widen or narrow
// both surfaces at once.
type MarkerMode int

const (
	// MarkerStrict matches a key only as an explicit "key=" or "key:" pair, in
	// the underscore or the hyphen spelling, plus the oauth:, authorization
	// and bearer forms. It suits values a person typed, such as config
	// settings, where a bare word like "authorization" can be legitimate.
	MarkerStrict MarkerMode = iota
	// MarkerLoose also matches a compound key and "authorization" as bare
	// words. It suits text twi writes itself, such as debug-log attributes,
	// where any mention of a credential name is worth hiding.
	MarkerLoose
)

var (
	strictMarkers = append(keyPairMarkers(withHyphenSpellings(credentialKeys)),
		"oauth:", "authorization=", "authorization: bearer", "authorization: oauth", "bearer ", "bearer%20")
	looseMarkers = append(looseKeyMarkers(credentialKeys),
		"oauth:", "authorization", "bearer ")
)

// ContainsCredentialMarker reports whether value, compared case-insensitively,
// holds a credential-shaped substring under mode.
func ContainsCredentialMarker(value string, mode MarkerMode) bool {
	markers := strictMarkers
	if mode == MarkerLoose {
		markers = looseMarkers
	}
	lower := strings.ToLower(textsafe.Display(value))
	for _, marker := range markers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// withHyphenSpellings returns keys plus the hyphen spelling of each
// underscore key, without duplicates.
func withHyphenSpellings(keys []string) []string {
	spellings := make([]string, 0, 2*len(keys))
	seen := map[string]bool{}
	for _, key := range keys {
		for _, spelling := range []string{key, strings.ReplaceAll(key, "_", "-")} {
			if !seen[spelling] {
				seen[spelling] = true
				spellings = append(spellings, spelling)
			}
		}
	}
	return spellings
}

// keyPairMarkers returns "key=" and "key:" for every key.
func keyPairMarkers(keys []string) []string {
	markers := make([]string, 0, 2*len(keys))
	for _, key := range keys {
		markers = append(markers, key+"=", key+":")
	}
	return markers
}

// looseKeyMarkers returns each underscore compound key as a bare word and each
// word key as a "key=" or "key:" pair. Hyphen spellings are left out, as the
// debug-log scanner always has.
func looseKeyMarkers(keys []string) []string {
	markers := make([]string, 0, len(keys))
	for _, key := range keys {
		if strings.Contains(key, "-") {
			continue
		}
		if isWordKey(key) {
			markers = append(markers, keyPairMarkers([]string{key})...)
			continue
		}
		markers = append(markers, key)
	}
	return markers
}
