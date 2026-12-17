package helix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/secret"
)

var errTransportSentinel = errors.New("transport sentinel")

// TestCredentialSafeErrorKeepsCauseAndRedactsText pins NET-009: a transport
// failure keeps its cause chain for errors.Is and errors.As, while the text
// still omits the token the failing request echoed.
func TestCredentialSafeErrorKeepsCauseAndRedactsText(t *testing.T) {
	const token = "s3cr3t-transport-token"
	httpClient := &http.Client{Transport: oauthValidatorRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("dial %s: %w", token, errTransportSentinel)
	})}
	client := NewUsersClient(UsersClientConfig{HTTPClient: httpClient, OAuthToken: "oauth:" + token})

	_, err := client.GetUsers(context.Background(), broadcast.UserLookupRequest{UserIDs: []string{"42"}})

	if !errors.Is(err, errTransportSentinel) {
		t.Fatalf("GetUsers error = %v, want errors.Is to reach the transport sentinel", err)
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		t.Fatalf("GetUsers error = %v, want errors.As to reach *url.Error", err)
	}
	for _, text := range []string{err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err)} {
		if strings.Contains(text, token) {
			t.Fatalf("error text leaked the token: %q", text)
		}
	}
}

// TestCredentialsSourceDoesNotFlattenErrors guards against reintroducing the
// errors.New(redacted) pattern that discarded the cause chain.
func TestCredentialsSourceDoesNotFlattenErrors(t *testing.T) {
	source, err := os.ReadFile("credentials.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "errors.New(action") {
		t.Fatal("credentials.go builds an error with errors.New(action...), which drops the cause; use twitch.NewSafeError")
	}
}

func TestCredentialSafeErrorRedactsWrappedContextAndControlSplitTokens(t *testing.T) {
	creds := auth.TokenCredentials{
		OAuthToken:   "oauth:s3cr3t-token",
		RefreshToken: "refresh-token",
		ClientSecret: "client-secret",
	}
	for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded} {
		if got := credentialSafeError("call helix", sentinel, creds); got != sentinel {
			t.Fatalf("bare %v wrapped as %v, want unchanged", sentinel, got)
		}
		wrapped := fmt.Errorf("GET https://api.example?token=s3cr3t-\x1btoken&refresh=refresh-\x1btoken: %w", sentinel)
		got := credentialSafeError("call helix", wrapped, creds)
		if !errors.Is(got, sentinel) {
			t.Fatalf("wrapped error %v lost errors.Is(_, %v)", got, sentinel)
		}
		for _, leaked := range []string{"s3cr3t-token", "refresh-token", "\x1b"} {
			if strings.Contains(got.Error(), leaked) {
				t.Fatalf("wrapped context error leaked %q: %q", leaked, got.Error())
			}
		}
	}
}

func TestRequestAuthSecretsCoversPrefixedAndCaseInsensitiveBearer(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://api.example/helix/users", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "  bearer   OLD_REQUEST_SECRET  ")

	redactor := secret.NewRedactor(requestAuthSecrets("OAuth:NEW_LIVE_SECRET", req)...)
	got := redactor.RedactDisplay("echo oauth:NEW_LIVE_SECRET NEW_LIVE_SECRET OLD_REQUEST_SECRET")
	for _, leaked := range []string{"NEW_LIVE_SECRET", "OLD_REQUEST_SECRET"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("redacted text leaked %q: %q", leaked, got)
		}
	}

	req.Header.Set("Authorization", "Basic not-a-bearer")
	nilRedactor := secret.NewRedactor(requestAuthSecrets("oauth:LIVE_ONLY_SECRET", nil)...)
	if got := nilRedactor.RedactDisplay("echo LIVE_ONLY_SECRET"); strings.Contains(got, "LIVE_ONLY_SECRET") {
		t.Fatalf("nil-request redactor leaked bare live token: %q", got)
	}
	if got := secret.NewRedactor(requestAuthSecrets("", req)...).RedactDisplay("echo not-a-bearer"); !strings.Contains(got, "not-a-bearer") {
		t.Fatalf("non-bearer header unexpectedly treated as bearer secret: %q", got)
	}
}
