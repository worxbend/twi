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

	"github.com/worxbend/twi/internal/broadcast"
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
