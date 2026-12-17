package livechat

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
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
		detail := SafeDetail(err)
		if strings.Contains(detail, "verify username, OAuth token") {
			t.Errorf("SafeDetail(%v) = %q, want the real error, not credential guidance", err, detail)
		}
	}
}

func TestCredentialSafeDetailReportsRealAuthFailures(t *testing.T) {
	err := errors.Join(twitch.ErrAuthFailed, errors.New("login authentication failed"))
	detail := SafeDetail(err)
	for _, want := range []string{"OAuth token", "chat:read"} {
		if !strings.Contains(detail, want) {
			t.Errorf("SafeDetail = %q, want it to mention %q", detail, want)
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

func TestCredentialRedactionHandlesNilControlsAndConnectionStateErr(t *testing.T) {
	if credentialRedactedError(nil) != nil || credentialSafeError(nil) != nil {
		t.Fatal("nil error wrapper returned non-nil")
	}
	if got := redactCredentialText("bad \x1boauth:tok\x07"); strings.Contains(got, "tok") || strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("redactCredentialText = %q, want controls stripped and token redacted", got)
	}
	cause := fmt.Errorf("dial oauth:secret-token: %w", context.DeadlineExceeded)
	state := stateFromConnectionEvent(twitch.ConnectionEvent{Type: twitch.ConnectionEventDisconnect, Err: cause})
	if !errors.Is(state.Err, context.DeadlineExceeded) {
		t.Fatalf("ConnectionState.Err lost cause: %v", state.Err)
	}
	if strings.Contains(state.Err.Error(), "secret-token") {
		t.Fatalf("ConnectionState.Err leaked token: %q", state.Err.Error())
	}
}

func TestNoteConnectionPanicUsesRedactDisplay(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)

	var emitted ConnectionState
	noteConnectionPanic("oa\x1buth:tok123 https://user:url\x1bpass@example.com/ws\x07", func(state ConnectionState) {
		emitted = state
	})

	if emitted.Status != ConnectionFailed || emitted.Detail != connectionInternalError {
		t.Fatalf("emitted = %+v, want failed internal error", emitted)
	}
	got := buf.String()
	for _, bad := range []string{"tok123", "urlpass", "\x1b", "\x07"} {
		if strings.Contains(got, bad) {
			t.Fatalf("panic log leaked %q: %s", bad, got)
		}
	}
	if !strings.Contains(got, "%3Credacted%3E@example.com") {
		t.Fatalf("panic log missing redacted URL userinfo: %s", got)
	}
}
