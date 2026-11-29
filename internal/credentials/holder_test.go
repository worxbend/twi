package credentials

import (
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

func TestCredentialHolderReturnsInitialCredentials(t *testing.T) {
	t.Parallel()
	holder := NewHolder(auth.Credential{
		Login:   "viewer",
		Access:  "oauth:first",
		Refresh: "refresh-first",
		Client:  auth.ClientApp{ID: "client-id", Secret: "client-secret"},
	}, nil)
	got := holder.Current()
	if got.Access != "oauth:first" || got.Refresh != "refresh-first" {
		t.Fatalf("Current() = %#v, want the credentials it was built with", got)
	}
}

func TestCredentialHolderAppliesRefresh(t *testing.T) {
	t.Parallel()
	holder := NewHolder(auth.Credential{
		Access:  "oauth:old",
		Refresh: "refresh-old",
		Client:  auth.ClientApp{ID: "client-id"},
	}, nil)
	holder.ApplyRefresh(auth.RefreshResult{
		AccessToken:  secret.NewSecret("oauth:new"),
		RefreshToken: secret.NewSecret("refresh-new"),
	})

	got := holder.Current()
	if got.Access != "oauth:new" {
		t.Error("Access is not the refreshed token")
	}
	if got.Refresh != "refresh-new" {
		t.Error("Refresh is not the rotated refresh token")
	}
	if got.Client.ID != "client-id" {
		t.Errorf("Client.ID = %q, want it preserved across a refresh", got.Client.ID)
	}
}

// TestCredentialHolderKeepsRefreshTokenWhenNotRotated covers Twitch's actual
// behavior: it does not always issue a new refresh token, and the response
// then carries an empty one. Overwriting with that would discard a still-valid
// credential and make the next refresh impossible.
func TestCredentialHolderKeepsRefreshTokenWhenNotRotated(t *testing.T) {
	t.Parallel()
	holder := NewHolder(auth.Credential{
		Access:  "oauth:old",
		Refresh: "refresh-keep",
	}, nil)
	holder.ApplyRefresh(auth.RefreshResult{
		AccessToken: secret.NewSecret("oauth:new"),
	})

	if got := holder.Current().Refresh; got != "refresh-keep" {
		t.Fatal("Refresh was not preserved")
	}
}

func TestCredentialHolderIsSafeForConcurrentUse(t *testing.T) {
	t.Parallel()
	holder := NewHolder(auth.Credential{Access: "oauth:start"}, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			holder.ApplyRefresh(auth.RefreshResult{AccessToken: secret.NewSecret("oauth:next")})
		}
	}()
	for range 200 {
		_ = holder.Current()
	}
	<-done
}
