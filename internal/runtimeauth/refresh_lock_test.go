package runtimeauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/privatefs"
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

func isLocalFailure(err error) bool {
	var local interface{ LocalFailure() bool }
	return errors.As(err, &local) && local.LocalFailure()
}

func TestWithCredentialLockClassifiesLocalFailuresAndPreservesActionAndContext(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions and flock")
	}

	t.Run("missing state dir", func(t *testing.T) {
		t.Parallel()
		err := WithCredentialLock(context.Background(), paths.FromEnviron(nil), "k", func() error { return nil })
		if err == nil || !isLocalFailure(err) {
			t.Fatalf("missing state dir err = %v, want LocalFailure", err)
		}
	})

	t.Run("insecure auth-lock dir", func(t *testing.T) {
		t.Parallel()
		state := t.TempDir()
		lockDir := filepath.Join(state, "twi", refreshLockNamespace)
		if err := os.MkdirAll(lockDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockDir, 0o755); err != nil {
			t.Fatal(err)
		}
		err := WithCredentialLock(context.Background(), paths.FromEnviron([]string{"XDG_STATE_HOME=" + state}), "k", func() error { return nil })
		if !errors.Is(err, privatefs.ErrInsecure) || !isLocalFailure(err) {
			t.Fatalf("insecure dir err = %v, want ErrInsecure + LocalFailure", err)
		}
	})

	t.Run("insecure lock file", func(t *testing.T) {
		t.Parallel()
		state := t.TempDir()
		lockDir := filepath.Join(state, "twi", refreshLockNamespace)
		if err := os.MkdirAll(lockDir, 0o700); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte("k"))
		lockFile := filepath.Join(lockDir, hex.EncodeToString(hash[:])+".lock")
		if err := os.WriteFile(lockFile, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockFile, 0o644); err != nil {
			t.Fatal(err)
		}
		err := WithCredentialLock(context.Background(), paths.FromEnviron([]string{"XDG_STATE_HOME=" + state}), "k", func() error { return nil })
		if !errors.Is(err, privatefs.ErrInsecure) || !isLocalFailure(err) {
			t.Fatalf("insecure lock file err = %v, want ErrInsecure + LocalFailure", err)
		}
	})
}

func TestWithCredentialLockLeavesActionAndContextErrorsUntouched(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions and flock")
	}
	state := t.TempDir()
	env := paths.FromEnviron([]string{"XDG_STATE_HOME=" + state})

	actionErr := errors.New("upstream auth rejected")
	got := WithCredentialLock(context.Background(), env, "k", func() error { return actionErr })
	if !errors.Is(got, actionErr) || isLocalFailure(got) {
		t.Fatalf("action err = %v, want original non-local error", got)
	}

	held := make(chan struct{})
	release := make(chan struct{})
	go func() {
		_ = WithCredentialLock(context.Background(), env, "busy", func() error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	gotCancel := WithCredentialLock(ctx, env, "busy", func() error { return nil })
	if !errors.Is(gotCancel, context.Canceled) || isLocalFailure(gotCancel) {
		t.Fatalf("canceled lock wait err = %v, want untouched context.Canceled", gotCancel)
	}
}
