package secret_test

import (
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/textsafe"
)

// tokenShaped reports whether token looks like a Twitch token: at least 12
// ASCII letters and digits. Shorter or punctuated values could occur in the
// redaction marker or be rewritten by URL parsing, which proves nothing.
func tokenShaped(token string) bool {
	if len(token) < 12 {
		return false
	}
	for _, c := range []byte(token) {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9') {
			return false
		}
	}
	return true
}

// FuzzRedactDisplayNeverShowsTheSecret puts a known token into arbitrary
// text, whole and with a terminal control inside it, and requires that
// RedactDisplay never prints the token and always prints display-safe text.
func FuzzRedactDisplayNeverShowsTheSecret(f *testing.F) {
	const token = "abcdefghij0123456789"
	for _, seed := range [][2]string{
		{"token ", ""}, {"oauth:", " next"}, {"https://user:", "@example.com/path"}, {"Authorization: Bearer ", ""},
		{"abc\x1b[2J", "\u202e"}, {"access_token=", "&state=x"}, {`{"refresh_token":"`, `"}`}, {"", token},
		{"wss://", "@eventsub.example/ws?code=" + token}, {"\x9b", "\xff"},
	} {
		f.Add(token, seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, token, before, after string) {
		if !tokenShaped(token) {
			t.Skip("not a token-shaped secret")
		}
		redactor := secret.NewRedactor(secret.NewSecret(token))
		half := len(token) / 2
		for _, text := range []string{
			before + token + after,
			before + token[:half] + "\x1b" + token[half:] + after,
		} {
			got := redactor.RedactDisplay(text)
			if strings.Contains(got, token) {
				t.Fatalf("RedactDisplay(%q) = %q, which shows the secret", text, got)
			}
			if textsafe.NeedsSanitizing(got) {
				t.Fatalf("RedactDisplay(%q) = %q, which is not display-safe", text, got)
			}
		}
	})
}
