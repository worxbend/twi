package twitchtest

import (
	"context"
	"errors"
	"testing"

	"github.com/worxbend/twi/internal/auth"
)

func TestFakeTokenValidatorQueuesOutcomesAndRecordsRequests(t *testing.T) {
	wantErr := errors.New("validator failed")
	fake := NewFakeTokenValidator(
		FakeTokenValidationOutcome{
			Result: auth.TokenValidationResult{Status: auth.TokenValidationMissingScope, MissingScopes: []auth.Scope{auth.ScopeChatEdit}},
		},
		FakeTokenValidationOutcome{Err: wantErr},
	)

	credentials := auth.TokenCredentials{Username: "viewer", OAuthToken: "oauth:secret"}
	result, err := fake.ValidateToken(context.Background(), credentials)
	if err != nil {
		t.Fatalf("ValidateToken first error = %v", err)
	}
	if result.Status != auth.TokenValidationMissingScope {
		t.Fatalf("first status = %q, want missing_scope", result.Status)
	}

	_, err = fake.ValidateToken(context.Background(), credentials)
	if !errors.Is(err, wantErr) {
		t.Fatalf("second error = %v, want %v", err, wantErr)
	}

	requests := fake.Requests()
	if len(requests) != 2 {
		t.Fatalf("recorded requests = %d, want 2", len(requests))
	}
	if requests[0].Username != "viewer" || requests[0].OAuthToken != "oauth:secret" {
		t.Fatalf("first request = %#v, want original credentials", requests[0])
	}
}

func TestFakeTokenValidatorHonorsContextCancellation(t *testing.T) {
	fake := NewFakeTokenValidator(FakeTokenValidationOutcome{
		Result: auth.TokenValidationResult{Status: auth.TokenValidationValid},
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := fake.ValidateToken(ctx, auth.TokenCredentials{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ValidateToken error = %v, want context.Canceled", err)
	}
	if got := len(fake.Requests()); got != 0 {
		t.Fatalf("recorded requests = %d, want 0", got)
	}
}
