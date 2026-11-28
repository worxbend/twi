package app

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

// TestCredentialSafeDetailDoesNotMisreadTLSErrors is the regression this
// change exists for. Classification used to be strings.Contains(err, "auth"),
// so "x509: certificate signed by unknown authority" matched on "authority"
// and was reported as a rejected OAuth token -- sending anyone behind a
// corporate TLS proxy off to re-run a login that could never have helped.
func TestCredentialSafeDetailDoesNotMisreadTLSErrors(t *testing.T) {
	for _, err := range []error{
		errors.New("x509: certificate signed by unknown authority"),
		x509.UnknownAuthorityError{},
		errors.New("dial tcp: lookup irc.chat.twitch.tv: no such host"),
		errors.New("read tcp: connection reset by peer"),
		errors.New("i/o timeout"),
	} {
		detail := credentialSafeDetail(err)
		if strings.Contains(detail, "verify username, OAuth token") {
			t.Errorf("credentialSafeDetail(%v) = %q, want the real error, not credential guidance", err, detail)
		}
	}
}

func TestCredentialSafeDetailReportsRealAuthFailures(t *testing.T) {
	err := errors.Join(twitch.ErrAuthFailed, errors.New("login authentication failed"))
	detail := credentialSafeDetail(err)
	for _, want := range []string{"OAuth token", "chat:read"} {
		if !strings.Contains(detail, want) {
			t.Errorf("credentialSafeDetail = %q, want it to mention %q", detail, want)
		}
	}
}

// TestCredentialSafeSendErrorPreservesTheChain covers the second half of the bug:
// replacing an error with errors.New(redacted) kept credentials out of the
// display but discarded the cause, so every errors.Is check downstream
// silently stopped matching. The DeadlineExceeded branch in Reconnect could
// not fire for exactly this reason.
//
// credentialSafeSendError and the connect-side credentialSafeError share that
// wrapping; TestServiceChatSourceReconnectReturnsCredentialSafeDialError
// covers the connect side.
func TestCredentialSafeSendErrorPreservesTheChain(t *testing.T) {
	for _, sentinel := range []error{context.DeadlineExceeded, context.Canceled, twitch.ErrAuthFailed} {
		wrapped := credentialSafeSendError(fmt.Errorf("connect: %w", sentinel))
		if !errors.Is(wrapped, sentinel) {
			t.Errorf("credentialSafeSendError lost %v from the chain", sentinel)
		}
	}
}

// TestCredentialSafeSendErrorStillRedacts keeps the property the flattening was
// there to provide in the first place.
func TestCredentialSafeSendErrorStillRedacts(t *testing.T) {
	wrapped := credentialSafeSendError(errors.New("login failed for oauth:secret-token"))
	if strings.Contains(wrapped.Error(), "oauth:secret-token") {
		t.Fatalf("error leaked the token: %q", wrapped.Error())
	}
}
