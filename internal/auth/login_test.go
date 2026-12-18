package auth

import (
	"encoding/json"
	"fmt"
	"github.com/worxbend/twi/internal/secret"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestLoginRequestDefaultsToRequiredChatScopes(t *testing.T) {
	request := LoginRequest{}
	if got := request.RequiredScopes(); !reflect.DeepEqual(got, RequiredChatScopes()) {
		t.Fatalf("RequiredScopes = %#v, want default chat scopes", got)
	}

	request.Scopes = []Scope{ScopeChatRead}
	got := request.RequiredScopes()
	got[0] = ScopeChatEdit
	if request.Scopes[0] != ScopeChatRead {
		t.Fatalf("RequiredScopes returned mutable request backing slice")
	}
}

func TestLoginResultMissingRequiredScopes(t *testing.T) {
	result := LoginResult{
		Tokens: TokenSet{Scopes: []Scope{ScopeChatRead}},
	}
	if got := result.MissingRequiredScopes(); !reflect.DeepEqual(got, []Scope{ScopeChatEdit}) {
		t.Fatalf("missing = %#v, want chat:edit", got)
	}

	result.Scopes = RequiredChatScopes()
	if got := result.MissingRequiredScopes(); len(got) != 0 {
		t.Fatalf("missing = %#v, want none", got)
	}
}

func TestLoginTypesDoNotFormatSecrets(t *testing.T) {
	values := []any{
		LoginRequest{
			ClientSecret: secret.NewSecret("client-secret"),
			State:        secret.NewSecret("state-secret"),
		},
		LoginChallenge{
			AuthorizationURL: secret.NewSecret("https://id.example/authorize?state=state-secret"),
			State:            secret.NewSecret("state-secret"),
		},
		LoginCallback{
			Code:          secret.NewSecret("callback-code"),
			State:         secret.NewSecret("state-secret"),
			ExpectedState: secret.NewSecret("state-secret"),
		},
		LoginResult{
			Tokens: TokenSet{
				AccessToken:  secret.NewSecret("oauth:access-secret"),
				RefreshToken: secret.NewSecret("refresh-secret"),
			},
		},
	}

	for _, value := range values {
		formatted := fmt.Sprintf("%+v %#v", value, value)
		for _, raw := range []string{
			"client-secret",
			"state-secret",
			"callback-code",
			"oauth:access-secret",
			"access-secret",
			"refresh-secret",
		} {
			if strings.Contains(formatted, raw) {
				t.Fatalf("%T formatted output leaked %q: %s", value, raw, formatted)
			}
		}
	}
}

func TestLoginCallbackDenied(t *testing.T) {
	if !(LoginCallback{Error: "access_denied"}).Denied() {
		t.Fatal("Denied = false, want true")
	}
	if (LoginCallback{Code: secret.NewSecret("code")}).Denied() {
		t.Fatal("Denied = true for callback with code")
	}
}

func TestLoginCallbackFromQueryParsesRedirectRequest(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/callback?code=callback-code&state=state-secret&error=access_denied&error_description=user+denied", nil)

	callback := LoginCallbackFromQuery(request.URL.Query(), secret.NewSecret("expected-state"))
	if callback.Code.Reveal() != "callback-code" {
		t.Fatalf("code = %q, want callback-code", callback.Code.Reveal())
	}
	if callback.State.Reveal() != "state-secret" {
		t.Fatalf("state = %q, want state-secret", callback.State.Reveal())
	}
	if callback.ExpectedState.Reveal() != "expected-state" {
		t.Fatalf("expected state = %q, want expected-state", callback.ExpectedState.Reveal())
	}
	if callback.Error != "access_denied" || callback.ErrorDescription != "user denied" {
		t.Fatalf("error fields = %q/%q, want provider denial", callback.Error, callback.ErrorDescription)
	}

	formatted := fmt.Sprintf("%+v %#v", callback, callback)
	for _, raw := range []string{"callback-code", "state-secret", "expected-state"} {
		if strings.Contains(formatted, raw) {
			t.Fatalf("formatted callback leaked %q: %s", raw, formatted)
		}
	}
}

func TestLoginCallbackFromQueryParsesCallbackValues(t *testing.T) {
	query := url.Values{
		"code":              {"callback-code"},
		"state":             {"state-secret"},
		"error":             {" access_denied "},
		"error_description": {"user denied"},
	}

	callback := LoginCallbackFromQuery(query, secret.NewSecret("expected-state"))

	want := LoginCallback{
		Code:             secret.NewSecret("callback-code"),
		State:            secret.NewSecret("state-secret"),
		ExpectedState:    secret.NewSecret("expected-state"),
		Error:            "access_denied",
		ErrorDescription: "user denied",
	}
	if !reflect.DeepEqual(callback, want) {
		t.Fatalf("callback = %#v, want parsed query values", callback)
	}
}

func TestSecretFormattingRedactsByDefault(t *testing.T) {
	token := secret.NewSecret("oauth:secret-token")
	tokenSet := TokenSet{
		AccessToken:  token,
		RefreshToken: secret.NewSecret("refresh-secret"),
	}

	for _, formatted := range []string{
		fmt.Sprint(token),
		fmt.Sprintf("%#v", token),
		fmt.Sprintf("%v", tokenSet),
		fmt.Sprintf("%+v", tokenSet),
		fmt.Sprintf("%#v", tokenSet),
		fmt.Sprintf("%q", tokenSet),
	} {
		for _, raw := range []string{"oauth:secret-token", "secret-token", "refresh-secret"} {
			if strings.Contains(formatted, raw) {
				t.Fatalf("formatted value leaked %q: %s", raw, formatted)
			}
		}
		if !strings.Contains(formatted, secret.RedactedSecret) {
			t.Fatalf("formatted value = %q, want redaction marker", formatted)
		}
	}

	if got := token.Reveal(); got != "oauth:secret-token" {
		t.Fatalf("Reveal = %q, want raw secret for HTTP adapters and tests", got)
	}
}

func TestSecretStructuredEncodingRedactsByDefault(t *testing.T) {
	tokenSet := TokenSet{
		AccessToken:  secret.NewSecret("oauth:access-secret"),
		RefreshToken: secret.NewSecret("refresh-secret"),
	}

	encoded, err := json.Marshal(tokenSet)
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}
	got := string(encoded)
	for _, raw := range []string{"oauth:access-secret", "access-secret", "refresh-secret"} {
		if strings.Contains(got, raw) {
			t.Fatalf("encoded token set leaked %q: %s", raw, got)
		}
	}
	if strings.Count(got, "redacted") != 2 {
		t.Fatalf("encoded token set = %s, want two redacted secrets", got)
	}
}
