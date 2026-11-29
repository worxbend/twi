package runtimeauth

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/secret"
)

// savedStore is the private credential store several managers share: Reload
// reads it and Persist writes it. The next failSaves Persist calls fail.
type savedStore struct {
	mu        sync.Mutex
	creds     auth.TokenCredentials
	failSaves int
}

func newSavedStore(creds auth.TokenCredentials) *savedStore { return &savedStore{creds: creds} }

func (s *savedStore) reload(context.Context) (auth.TokenCredentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creds, nil
}

func (s *savedStore) persist(_ context.Context, rotation auth.RefreshResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSaves > 0 {
		s.failSaves--
		return errors.New("disk full")
	}
	s.creds = withRotation(s.creds, rotation)
	return nil
}

// write is another process saving its own rotation.
func (s *savedStore) write(access, refresh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.creds.OAuthToken, s.creds.RefreshToken = secret.NewSecret(access), secret.NewSecret(refresh)
}

func (s *savedStore) tokens() (access, refresh secret.Secret) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.creds.OAuthToken, s.creds.RefreshToken
}

// rotatingGrant is Twitch's refresh_token grant: each refresh token redeems
// once, for the next pair in pairs, and any other is invalid.
func rotatingGrant(pairs map[string][2]string) RefreshFunc {
	var mu sync.Mutex
	return func(_ context.Context, c auth.TokenCredentials) (auth.RefreshResult, error) {
		mu.Lock()
		defer mu.Unlock()
		next, ok := pairs[c.RefreshToken.Reveal()]
		if !ok {
			return auth.RefreshResult{}, &auth.TokenStatusError{Status: http.StatusBadRequest, Detail: "Invalid refresh token"}
		}
		delete(pairs, c.RefreshToken.Reveal())
		return auth.RefreshResult{AccessToken: secret.NewSecret(next[0]), RefreshToken: secret.NewSecret(next[1])}, nil
	}
}

// expiredOld calls the starting token "old" expired and every other valid.
func expiredOld() auth.TokenValidator {
	return validatorFunc(func(_ context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
		if c.OAuthToken == "old" || c.OAuthToken == "oauth:old" {
			return auth.TokenValidationResult{Status: auth.TokenValidationExpired}, nil
		}
		return validResult(), nil
	})
}

// A rotation whose save failed is still the newest token. The next refresh
// must not take the stale saved token for another process's rotation: that
// would install a dead access token and drop the only live refresh token.
func TestRefreshAfterFailedSaveKeepsTheUnsavedRotation(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store := newSavedStore(refreshCredentials())
	store.failSaves = 1
	manager := New(Config{Credentials: refreshCredentials(), Required: []auth.Scope{auth.ScopeChatRead}, Validator: expiredOld(),
		Refresh: rotatingGrant(map[string][2]string{"refresh": {"t1", "r1"}, "r1": {"t2", "r2"}}), Reload: store.reload, Persist: store.persist})
	if err := manager.Refresh(context.Background()); !errors.Is(err, auth.ErrCredentialStore) {
		t.Fatalf("first Refresh error = %v, want the failed save", err)
	}

	err := manager.Refresh(context.Background())

	if err != nil || manager.Token() != "oauth:t2" || manager.Credentials().RefreshToken != "r2" {
		t.Fatalf("Refresh error = %v token %q refresh %q, want the r1 rotation to t2/r2", err, manager.Token(), manager.Credentials().RefreshToken)
	}
	if access, refresh := store.tokens(); access != "oauth:t2" || refresh != "r2" {
		t.Fatalf("saved %q/%q, want t2/r2 saved over the stale token", access, refresh)
	}
}

// A failed save does not stop the manager adopting a rotation another
// process saved afterwards.
func TestRefreshAfterFailedSaveAdoptsAnotherProcessRotation(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	store := newSavedStore(refreshCredentials())
	store.failSaves = 1
	manager := New(Config{Credentials: refreshCredentials(), Required: []auth.Scope{auth.ScopeChatRead}, Validator: expiredOld(),
		Refresh: rotatingGrant(map[string][2]string{"refresh": {"t1", "r1"}}), Reload: store.reload, Persist: store.persist})
	if err := manager.Refresh(context.Background()); !errors.Is(err, auth.ErrCredentialStore) {
		t.Fatalf("first Refresh error = %v, want the failed save", err)
	}
	store.write("oauth:other", "other-refresh")

	if err := manager.Refresh(context.Background()); err != nil || manager.Token() != "oauth:other" {
		t.Fatalf("Refresh error = %v token %q, want the other process's token adopted", err, manager.Token())
	}
}

// Twitch redeems the refresh token as soon as it answers. A caller whose
// deadline ends mid-grant must not leave that rotation unsaved: the grant and
// the save run on their own time.
func TestRotationOutlivesTheCallerContext(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := newSavedStore(refreshCredentials())
	var grantErr error
	persisted := make(chan error, 1)
	manager := New(Config{Credentials: refreshCredentials(), Required: []auth.Scope{auth.ScopeChatRead}, Validator: expiredOld(),
		Refresh: func(grantCtx context.Context, _ auth.TokenCredentials) (auth.RefreshResult, error) {
			cancel()
			grantErr = grantCtx.Err()
			return auth.RefreshResult{AccessToken: "t1", RefreshToken: "r1"}, nil
		},
		Reload: store.reload,
		Persist: func(persistCtx context.Context, rotation auth.RefreshResult) error {
			err := persistCtx.Err()
			if err == nil {
				err = store.persist(persistCtx, rotation)
			}
			persisted <- err
			return err
		}})

	_ = manager.Refresh(ctx)

	if persistErr := <-persisted; grantErr != nil || persistErr != nil {
		t.Fatalf("grant context error = %v, persist context error = %v; want both alive after the caller gave up", grantErr, persistErr)
	}
	if access, _ := store.tokens(); access != "oauth:t1" {
		t.Fatalf("saved access %q, want the redeemed rotation saved", access)
	}
}
