package auth

import (
	"context"
	"errors"
	"fmt"
	"github.com/worxbend/twi/internal/secret"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

// Remote text in OAuth errors reaches the terminal through the login error
// printer, so it must carry no escape sequences (SEC-026).
func TestOAuthStatusErrorSanitisesRemoteBody(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		want     string
		unwanted []string
	}{
		{
			name:     "raw body with OSC title sequence",
			body:     "\x1b]0;x\x07bad",
			want:     "HTTP 400: ]0;xbad",
			unwanted: []string{"\x1b", "\x07"},
		},
		{
			name:     "JSON description with escaped ESC",
			body:     `{"error":"invalid_grant","error_description":"\u001b[2Jwiped"}`,
			want:     "HTTP 400: [2Jwiped",
			unwanted: []string{"\x1b"},
		},
		{
			name:     "bidi override",
			body:     "evil\u202etxt.exe",
			want:     "HTTP 400: eviltxt.exe",
			unwanted: []string{"\u202e"},
		},
		{
			name:     "secret split by an escape byte is still redacted",
			body:     "client-\x1bsecret",
			want:     "HTTP 400: " + secret.RedactedSecret,
			unwanted: []string{"client-secret", "secret"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := completeLoginAgainstTokenBody(t, tt.body)
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), tt.want)
			}
			assertTextDoesNotLeak(t, err.Error(), tt.unwanted...)
		})
	}
}

func TestOAuthStatusErrorCapsRemoteBody(t *testing.T) {
	err := completeLoginAgainstTokenBody(t, strings.Repeat("é", maxOAuthResponseBodySize))

	_, detail, found := strings.Cut(err.Error(), "HTTP 400: ")
	if !found {
		t.Fatalf("error = %q, want an HTTP 400 detail", err.Error())
	}
	if got := utf8.RuneCountInString(detail); got != maxRemoteErrorDetailRunes {
		t.Fatalf("detail runes = %d, want %d", got, maxRemoteErrorDetailRunes)
	}
}

func TestOAuthStatusErrorCapDoesNotExposeSecretPrefix(t *testing.T) {
	body := strings.Repeat("a", maxRemoteErrorDetailRunes-6) + "client-secret"

	err := completeLoginAgainstTokenBody(t, body)

	assertTextDoesNotLeak(t, err.Error(), "client")
}

func TestOAuthDeniedErrorSanitisesCallbackText(t *testing.T) {
	flow, challenge := beginTestOAuthLogin(t, "http://127.0.0.1:1")

	_, err := flow.CompleteLogin(context.Background(), LoginCallback{
		State:            secret.NewSecret("state-secret"),
		ExpectedState:    challenge.State,
		Error:            "access_denied\x1b[31m",
		ErrorDescription: "\x1b]0;pwned\x07user said no " + strings.Repeat("x", 2*maxRemoteErrorDetailRunes),
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want denied authorization")
	}
	text := err.Error()
	if !strings.Contains(text, "authorization denied (access_denied[31m): ]0;pwneduser said no ") {
		t.Fatalf("error = %q, want sanitised code and description", text)
	}
	assertTextDoesNotLeak(t, text, "\x1b", "\x07")
	if _, detail, _ := strings.Cut(text, "): "); utf8.RuneCountInString(detail) != maxRemoteErrorDetailRunes {
		t.Fatalf("description runes = %d, want %d", utf8.RuneCountInString(detail), maxRemoteErrorDetailRunes)
	}
}

func TestOAuthDeniedErrorDefaultsCodeWhenSanitisedAway(t *testing.T) {
	flow, challenge := beginTestOAuthLogin(t, "http://127.0.0.1:1")

	_, err := flow.CompleteLogin(context.Background(), LoginCallback{
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
		Error:         "\x1b\x07",
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want denied authorization")
	}
	if !strings.Contains(err.Error(), "authorization denied (access_denied)") {
		t.Fatalf("error = %q, want default access_denied code", err.Error())
	}
}

// completeLoginAgainstTokenBody runs a login whose token endpoint answers HTTP
// 400 with body, and returns the resulting error.
func completeLoginAgainstTokenBody(t *testing.T, body string) error {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)

	flow, challenge := beginTestOAuthLogin(t, server.URL)
	_, err := flow.CompleteLogin(context.Background(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want token endpoint error")
	}
	return err
}

func beginTestOAuthLogin(t *testing.T, tokenEndpoint string) (*TwitchOAuthLoginFlow, LoginChallenge) {
	t.Helper()
	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: tokenEndpoint + "/authorize",
		TokenEndpoint:     tokenEndpoint,
		ValidateEndpoint:  tokenEndpoint + "/validate",
	})
	challenge, err := flow.BeginLogin(context.Background(), LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}
	return flow, challenge
}

func TestTwitchOAuthLoginFlowDoesNotExposeRawWrappedErrors(t *testing.T) {
	rawErr := errors.New("transport leaked code=callback-code client_secret=client-secret state=state-secret")
	flow := NewTwitchOAuthLoginFlow(TwitchOAuthLoginFlowConfig{
		AuthorizeEndpoint: "https://id.example/oauth2/authorize",
		TokenEndpoint:     "https://id.example/oauth2/token",
		ValidateEndpoint:  "https://id.example/oauth2/validate",
		HTTPClient: &http.Client{Transport: oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return nil, rawErr
		})},
	})
	challenge, err := flow.BeginLogin(context.Background(), LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}

	_, err = flow.CompleteLogin(context.Background(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil {
		t.Fatal("CompleteLogin error = nil, want transport error")
	}
	if errors.Unwrap(err) != nil {
		t.Fatalf("wrapped error = %#v, want no raw non-context cause", errors.Unwrap(err))
	}
	formatted := fmt.Sprintf("%+v %#v", err, err)
	if !strings.Contains(formatted, "exchange Twitch OAuth code") {
		t.Fatalf("formatted error = %q, want exchange action", formatted)
	}
	assertTextDoesNotLeak(t, formatted, "callback-code", "client-secret", "state-secret")
}

// A 307 or 308 makes Go replay the form, client secret and code included, to
// the new host; the exchange must stop at the redirect instead.
func TestTwitchOAuthLoginFlowDoesNotForwardCodeToRedirect(t *testing.T) {
	forwarded := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	flow, challenge := beginTestOAuthLogin(t, server.URL)
	_, err := flow.CompleteLogin(context.Background(), LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: challenge.State,
	})
	if err == nil || forwarded {
		t.Fatalf("CompleteLogin error = %v forwarded = %t, want the redirect refused", err, forwarded)
	}
	if !strings.Contains(err.Error(), "exchange Twitch OAuth code: Twitch returned HTTP 307") {
		t.Fatalf("error = %q, want the redirect status", err.Error())
	}
}
