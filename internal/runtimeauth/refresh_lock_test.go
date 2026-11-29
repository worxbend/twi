package runtimeauth

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
)

// A refresh takes its cross-process lock under Config.Env's state
// directory, so a caller with an injected environment never touches the
// process's.
func TestRefreshLockUsesTheConfiguredEnv(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	valid := validatorFunc(func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error) {
		return auth.TokenValidationResult{Status: auth.TokenValidationValid, Identity: auth.TokenIdentity{Login: "reader", UserID: "42"}, Scopes: []auth.Scope{auth.ScopeChatRead}}, nil
	})
	manager := New(Config{
		Credentials: auth.TokenCredentials{Username: "reader", OAuthToken: "oauth:old", RefreshToken: "refresh", ClientID: "client"},
		Required:    []auth.Scope{auth.ScopeChatRead},
		Validator:   valid,
		Refresh: func(context.Context, auth.TokenCredentials) (auth.RefreshResult, error) {
			return auth.RefreshResult{AccessToken: "new", RefreshToken: "refresh"}, nil
		},
		Env: paths.FromEnviron([]string{"XDG_STATE_HOME=" + state}),
	})
	if err := manager.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh = %v", err)
	}
	if _, err := os.Stat(filepath.Join(state, "twi", refreshLockNamespace)); err != nil {
		t.Fatalf("refresh lock not under the injected state dir: %v", err)
	}
}
