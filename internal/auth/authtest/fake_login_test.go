package authtest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

func TestFakeLoginFlowQueuesOutcomesAndRecordsRequests(t *testing.T) {
	fake := NewFakeLoginFlow()
	challenge := auth.LoginChallenge{
		AuthorizationURL: secret.NewSecret("https://id.example/authorize?state=state-secret"),
		State:            secret.NewSecret("state-secret"),
		Scopes:           auth.RequiredChatScopes(),
	}
	result := auth.LoginResult{
		Identity: auth.Identity{UserID: "42", Login: "viewer"},
		Tokens: auth.TokenSet{
			AccessToken:  secret.NewSecret("oauth:access-secret"),
			RefreshToken: secret.NewSecret("refresh-secret"),
			Scopes:       auth.RequiredChatScopes(),
		},
	}
	fake.QueueBegin(challenge, nil)
	fake.QueueComplete(result, nil)

	request := auth.LoginRequest{
		ClientID:     "client-id",
		ClientSecret: secret.NewSecret("client-secret"),
		RedirectURI:  "http://127.0.0.1/callback",
		State:        secret.NewSecret("state-secret"),
	}
	gotChallenge, err := fake.BeginLogin(context.Background(), request)
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}
	if gotChallenge.AuthorizationURL.Reveal() != challenge.AuthorizationURL.Reveal() {
		t.Fatalf("challenge URL = %q, want queued URL", gotChallenge.AuthorizationURL.Reveal())
	}

	callback := auth.LoginCallback{
		Code:          secret.NewSecret("callback-code"),
		State:         secret.NewSecret("state-secret"),
		ExpectedState: secret.NewSecret("state-secret"),
	}
	gotResult, err := fake.CompleteLogin(context.Background(), callback)
	if err != nil {
		t.Fatalf("CompleteLogin error = %v", err)
	}
	if gotResult.Identity.Login != "viewer" || gotResult.Tokens.AccessToken.Reveal() != "oauth:access-secret" {
		t.Fatalf("result = %#v, want queued login result", gotResult)
	}

	beginRequests := fake.BeginRequests()
	if len(beginRequests) != 1 || beginRequests[0].ClientSecret.Reveal() != "client-secret" {
		t.Fatalf("begin requests = %#v, want original request", beginRequests)
	}
	completeCalls := fake.CompleteCalls()
	if len(completeCalls) != 1 || completeCalls[0].Code.Reveal() != "callback-code" {
		t.Fatalf("complete calls = %#v, want original callback", completeCalls)
	}
}

func TestFakeLoginFlowDefaultsAndCancellation(t *testing.T) {
	wantErr := errors.New("login failed")
	fake := NewFakeLoginFlow()
	fake.SetDefaultBegin(auth.LoginChallenge{}, wantErr)
	fake.SetDefaultComplete(auth.LoginResult{}, wantErr)

	if _, err := fake.BeginLogin(context.Background(), auth.LoginRequest{}); !errors.Is(err, wantErr) {
		t.Fatalf("BeginLogin default error = %v, want %v", err, wantErr)
	}
	if _, err := fake.CompleteLogin(context.Background(), auth.LoginCallback{}); !errors.Is(err, wantErr) {
		t.Fatalf("CompleteLogin default error = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := fake.BeginLogin(ctx, auth.LoginRequest{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("BeginLogin canceled error = %v, want context.Canceled", err)
	}
	if _, err := fake.CompleteLogin(ctx, auth.LoginCallback{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("CompleteLogin canceled error = %v, want context.Canceled", err)
	}
	if got := len(fake.BeginRequests()); got != 1 {
		t.Fatalf("begin requests = %d, want only uncanceled default call", got)
	}
	if got := len(fake.CompleteCalls()); got != 1 {
		t.Fatalf("complete calls = %d, want only uncanceled default call", got)
	}
}

func TestFakeLoginFlowClonesScopeSlices(t *testing.T) {
	fake := NewFakeLoginFlow()
	requestScopes := []auth.Scope{auth.ScopeChatRead}
	challengeScopes := []auth.Scope{auth.ScopeChatRead}
	resultScopes := []auth.Scope{auth.ScopeChatRead}
	tokenScopes := []auth.Scope{auth.ScopeChatRead}

	fake.QueueBegin(auth.LoginChallenge{Scopes: challengeScopes}, nil)
	fake.QueueComplete(auth.LoginResult{
		Scopes: resultScopes,
		Tokens: auth.TokenSet{Scopes: tokenScopes},
	}, nil)

	challengeScopes[0] = auth.ScopeChatEdit
	resultScopes[0] = auth.ScopeChatEdit
	tokenScopes[0] = auth.ScopeChatEdit

	challenge, err := fake.BeginLogin(context.Background(), auth.LoginRequest{Scopes: requestScopes})
	if err != nil {
		t.Fatalf("BeginLogin error = %v", err)
	}
	requestScopes[0] = auth.ScopeChatEdit
	if got := challenge.Scopes; !reflect.DeepEqual(got, []auth.Scope{auth.ScopeChatRead}) {
		t.Fatalf("challenge scopes = %#v, want queued snapshot", got)
	}
	challenge.Scopes[0] = auth.ScopeChatEdit

	result, err := fake.CompleteLogin(context.Background(), auth.LoginCallback{})
	if err != nil {
		t.Fatalf("CompleteLogin error = %v", err)
	}
	if got := result.Scopes; !reflect.DeepEqual(got, []auth.Scope{auth.ScopeChatRead}) {
		t.Fatalf("result scopes = %#v, want queued snapshot", got)
	}
	if got := result.Tokens.Scopes; !reflect.DeepEqual(got, []auth.Scope{auth.ScopeChatRead}) {
		t.Fatalf("token scopes = %#v, want queued snapshot", got)
	}

	requests := fake.BeginRequests()
	if got := requests[0].Scopes; !reflect.DeepEqual(got, []auth.Scope{auth.ScopeChatRead}) {
		t.Fatalf("recorded request scopes = %#v, want request snapshot", got)
	}
	requests[0].Scopes[0] = auth.ScopeChatEdit
	if got := fake.BeginRequests()[0].Scopes; !reflect.DeepEqual(got, []auth.Scope{auth.ScopeChatRead}) {
		t.Fatalf("recorded request scopes after caller mutation = %#v, want stable snapshot", got)
	}
}
