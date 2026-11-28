package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
)

// TestPrintLoginErrorSanitisesRemoteText pins T-183: a login error can carry
// remote text (a token endpoint body, a callback description) to stderr. The
// printer strips terminal controls before redacting, keeps the prose around
// "code:" readable, and still redacts a secret an escape byte tried to split.
func TestPrintLoginErrorSanitisesRemoteText(t *testing.T) {
	var stderr bytes.Buffer
	err := errors.New("exchange Twitch OAuth code: Twitch returned HTTP 400: \x1b]0;pwned\x07 split\x1bsecret")

	printLoginError(&stderr, "login", err, auth.NewRedactor(auth.NewSecret("splitsecret")))

	got := stderr.String()
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("stderr = %q, want terminal controls removed", got)
	}
	if strings.Contains(got, "splitsecret") {
		t.Fatal("stderr leaked a secret split by an escape byte")
	}
	if !strings.Contains(got, "login: exchange Twitch OAuth code: Twitch returned HTTP 400") {
		t.Fatalf("stderr = %q, want the error prose kept", got)
	}
}
