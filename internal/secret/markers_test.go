package secret

import (
	"strings"
	"testing"
)

func TestContainsCredentialMarker(t *testing.T) {
	for _, tc := range []struct {
		name   string
		value  string
		strict bool
		loose  bool
	}{
		{"key pair", "access_token=x", true, true},
		{"hyphen key pair", "access-token=x", true, false},
		{"hyphen compound code key", "code-verifier:x", true, false},
		{"bare compound key", "refresh_token", false, true},
		{"word key pair", "STATE:x", true, true},
		{"word key prose", "connection state", false, false},
		{"oauth prefix", "OAuth:abc", true, true},
		{"bare authorization", "Authorization", false, true},
		{"authorization pair", "authorization=x", true, true},
		{"bearer header", "authorization: Bearer x", true, true},
		{"escaped bearer", "bearer%20x", true, false},
		{"plain text", "https://example.com/callback", false, false},
		{"empty", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContainsCredentialMarker(tc.value, MarkerStrict); got != tc.strict {
				t.Errorf("strict(%q) = %v, want %v", tc.value, got, tc.strict)
			}
			if got := ContainsCredentialMarker(tc.value, MarkerLoose); got != tc.loose {
				t.Errorf("loose(%q) = %v, want %v", tc.value, got, tc.loose)
			}
		})
	}
}

// TestRedactorCoversEveryCredentialKey keeps the Redactor and the marker
// scanners on one vocabulary: each key the scanners know is also redacted.
func TestRedactorCoversEveryCredentialKey(t *testing.T) {
	const value = "s3cretvalue9"
	for _, key := range credentialKeys {
		input := key + "=" + value
		if got := NewRedactor().Redact(input); strings.Contains(got, value) {
			t.Errorf("Redact(%q) = %q, still contains the value", input, got)
		}
		if !ContainsCredentialMarker(input, MarkerStrict) {
			t.Errorf("ContainsCredentialMarker(%q, MarkerStrict) = false, want true", input)
		}
	}
}
