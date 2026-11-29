package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

// idAnswer is one canned id.twitch.tv response.
type idAnswer struct {
	status int
	body   string
}

var (
	idRevoked      = idAnswer{status: http.StatusOK}
	idInvalidToken = idAnswer{status: http.StatusBadRequest, body: `{"status":400,"message":"Invalid token"}`}
	idDown         = idAnswer{status: http.StatusServiceUnavailable, body: `{"message":"saved-access saved-refresh client-secret"}`}
)

// fakeTwitchID is an id.twitch.tv stand-in. /revoke serves its answers in
// order and repeats the last; /token serves one answer. Every form is kept,
// and, when store is set, whether it still held a record at each revoke.
type fakeTwitchID struct {
	mu     sync.Mutex
	store  storage.CredentialStore
	revoke []idAnswer
	token  idAnswer
	seen   idRequests
}

// idRequests is what a fakeTwitchID received.
type idRequests struct {
	revokes, grants []url.Values
	savedAtRevoke   []bool
}

// installFakeTwitchID points r's token endpoint at a new fakeTwitchID.
func installFakeTwitchID(t *testing.T, r *runner, token idAnswer, revoke ...idAnswer) *fakeTwitchID {
	t.Helper()
	fake := &fakeTwitchID{revoke: revoke, token: token}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	r.tokenEndpoint = auth.TokenEndpoint{URL: server.URL + "/token", RevokeURL: server.URL + "/revoke"}
	return fake
}

func (f *fakeTwitchID) serve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	answer := f.token
	if r.URL.Path == "/revoke" {
		answer = f.revoke[min(len(f.seen.revokes), len(f.revoke)-1)]
		f.seen.revokes = append(f.seen.revokes, r.PostForm)
		if f.store != nil {
			_, present, _ := f.store.LoadCredentials(r.Context())
			f.seen.savedAtRevoke = append(f.seen.savedAtRevoke, present)
		}
	} else {
		f.seen.grants = append(f.seen.grants, r.PostForm)
	}
	f.mu.Unlock()
	w.WriteHeader(answer.status)
	fmt.Fprint(w, answer.body)
}

// requests returns what the fake received so far; the server goroutine
// appends under mu, so a test reads only through it.
func (f *fakeTwitchID) requests() idRequests {
	f.mu.Lock()
	defer f.mu.Unlock()
	return idRequests{revokes: slices.Clone(f.seen.revokes), grants: slices.Clone(f.seen.grants), savedAtRevoke: slices.Clone(f.seen.savedAtRevoke)}
}

func savedRecord() storage.CredentialRecord {
	return storage.CredentialRecord{Login: "viewer", ClientID: "saved-client", AccessToken: "saved-access", RefreshToken: "saved-refresh"}
}

// installSavedDefault seeds the default store with savedRecord.
func installSavedDefault(r *runner) *storagetest.MemoryCredentialStore {
	store := installMemoryCredentialStore(r)
	store.SetCredentials(savedRecord())
	return store
}

// installSavedNamed seeds the store of account work with savedRecord.
func installSavedNamed(t *testing.T, r *runner) *storagetest.MemoryCredentialStore {
	t.Helper()
	store := storagetest.NewMemoryCredentialStore()
	store.SetCredentials(savedRecord())
	r.newNamedCredentialStore = func(name string) (storage.CredentialStore, error) {
		if name != "work" {
			t.Errorf("account = %q, want work", name)
		}
		return store, nil
	}
	return store
}

func assertDeleted(t *testing.T, store storage.CredentialStore) {
	t.Helper()
	if _, present, err := store.LoadCredentials(context.Background()); present || err != nil {
		t.Fatalf("saved credentials present=%t err=%v, want deleted", present, err)
	}
}

func assertNoTokens(t *testing.T, run cliResult) {
	t.Helper()
	for _, token := range []string{"saved-access", "saved-refresh", "fresh-access", "client-secret"} {
		if strings.Contains(run.stdout+run.stderr, token) {
			t.Fatalf("output carries %q: stdout %q stderr %q", token, run.stdout, run.stderr)
		}
	}
}

func TestLogoutRevokesThenDeletes(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedDefault(r)
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)
	fake.store = store

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 0 || !strings.Contains(run.stdout, "Revoked the saved Twitch token") || run.stderr != "" {
		t.Fatalf("exit %d stdout %q stderr %q, want 0 and a revoked notice", run.code, run.stdout, run.stderr)
	}
	seen := fake.requests()
	if len(seen.revokes) != 1 || seen.revokes[0].Get("token") != "saved-access" || seen.revokes[0].Get("client_id") != "saved-client" || !seen.savedAtRevoke[0] {
		t.Fatalf("requests = %+v, want one revoke of the saved token before the delete", seen)
	}
	assertDeleted(t, store)
	assertNoTokens(t, run)
}

// A failed revocation still deletes the saved credentials, warns that the
// token stays usable at Twitch, and exits 4 so a script can tell.
func TestLogoutRevokeFailureStillDeletes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, r *runner)
	}{
		{name: "Twitch refuses", setup: func(t *testing.T, r *runner) {
			installFakeTwitchID(t, r, idAnswer{}, idDown)
		}},
		{name: "network down", setup: func(t *testing.T, r *runner) {
			server := httptest.NewServer(http.NotFoundHandler())
			server.Close()
			r.tokenEndpoint = auth.TokenEndpoint{URL: server.URL, RevokeURL: server.URL}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			store := installSavedDefault(r)
			tt.setup(t, r)

			run := runCLI(t, r, "logout", "--config", missingConfig(t))

			if run.code != 4 || !strings.Contains(run.stderr, "warning: could not revoke the saved Twitch token") || !strings.Contains(run.stdout, "Deleted the saved credentials") {
				t.Fatalf("exit %d stdout %q stderr %q, want 4 with a warning and a deleted notice", run.code, run.stdout, run.stderr)
			}
			assertDeleted(t, store)
			assertNoTokens(t, run)
		})
	}
}

func TestLogoutWithoutClientIDCannotRevoke(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installMemoryCredentialStore(r)
	store.SetCredentials(storage.CredentialRecord{Login: "viewer", AccessToken: "saved-access"})
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 4 || !strings.Contains(run.stderr, "client ID") || len(fake.requests().revokes) != 0 {
		t.Fatalf("exit %d stderr %q revokes %d, want 4 naming the missing client ID", run.code, run.stderr, len(fake.requests().revokes))
	}
	assertDeleted(t, store)
}

// A record saved without a client ID is revoked for the configured one, as
// chat would use it (credentials.Resolve fills the same gap).
func TestLogoutUsesTheConfiguredClientIDForARecordWithoutOne(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_ID=config-client")
	store := installMemoryCredentialStore(r)
	store.SetCredentials(storage.CredentialRecord{Login: "viewer", AccessToken: "saved-access"})
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if revokes := fake.requests().revokes; run.code != 0 || len(revokes) != 1 || revokes[0].Get("client_id") != "config-client" {
		t.Fatalf("exit %d stderr %q revokes %v, want one revoke for config-client", run.code, run.stderr, revokes)
	}
	assertDeleted(t, store)
}

func TestLogoutOfAnAlreadyInvalidToken(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installMemoryCredentialStore(r)
	store.SetCredentials(storage.CredentialRecord{Login: "viewer", ClientID: "saved-client", AccessToken: "saved-access"})
	installFakeTwitchID(t, r, idAnswer{}, idInvalidToken)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 0 || !strings.Contains(run.stdout, "already invalid") {
		t.Fatalf("exit %d stdout %q stderr %q, want 0 and an already-invalid notice", run.code, run.stdout, run.stderr)
	}
	assertDeleted(t, store)
}

// An expired access token is refreshed with the configured client secret,
// and the fresh token is revoked.
func TestLogoutRefreshesWithTheConfiguredClientSecret(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	store := installSavedDefault(r)
	refreshed := idAnswer{status: http.StatusOK, body: `{"access_token":"fresh-access","refresh_token":"fresh-refresh"}`}
	fake := installFakeTwitchID(t, r, refreshed, idInvalidToken, idRevoked)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	seen := fake.requests()
	if run.code != 0 || len(seen.grants) != 1 || seen.grants[0].Get("client_secret") != "client-secret" || seen.grants[0].Get("refresh_token") != "saved-refresh" {
		t.Fatalf("exit %d stderr %q grants %v, want a refresh with the configured secret", run.code, run.stderr, seen.grants)
	}
	if len(seen.revokes) != 2 || seen.revokes[1].Get("token") != "fresh-access" {
		t.Fatalf("revokes = %v, want the fresh token revoked second", seen.revokes)
	}
	assertDeleted(t, store)
	assertNoTokens(t, run)
}

func TestLogoutLocalOnlySkipsRevocationAndConfig(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedDefault(r)
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--local-only", "--config", unparsableConfig(t))

	if run.code != 0 || len(fake.requests().revokes) != 0 || !strings.Contains(run.stdout, "Did not revoke") {
		t.Fatalf("exit %d stdout %q stderr %q revokes %d, want 0 and no revoke", run.code, run.stdout, run.stderr, len(fake.requests().revokes))
	}
	assertDeleted(t, store)
}

func TestLogoutWithoutSavedCredentials(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	installMemoryCredentialStore(r)
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 0 || !strings.Contains(run.stdout, "No saved credentials") || len(fake.requests().revokes) != 0 {
		t.Fatalf("exit %d stdout %q revokes %d, want 0 and nothing revoked", run.code, run.stdout, len(fake.requests().revokes))
	}
}

// Credentials that cannot be read (a too-open file, say) cannot be revoked,
// but are still deleted, as `account remove` always could (SEC-006).
func TestLogoutLoadFailureStillDeletes(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedDefault(r)
	store.SetErrors(errors.New("file mode too open"), nil, nil)
	fake := installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 4 || !strings.Contains(run.stderr, "file mode too open") || store.DeleteCount() != 1 || len(fake.requests().revokes) != 0 {
		t.Fatalf("exit %d stderr %q deletes %d revokes %d, want 4, a warning and one delete", run.code, run.stderr, store.DeleteCount(), len(fake.requests().revokes))
	}
}

func TestLogoutDeleteFailureIsLocalStorage(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedDefault(r)
	store.SetErrors(nil, nil, errors.New("read-only directory"))
	installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--config", missingConfig(t))

	if run.code != 7 || !strings.Contains(run.stderr, "delete credentials: read-only directory") {
		t.Fatalf("exit %d stderr %q, want 7 naming the delete failure", run.code, run.stderr)
	}
}

func TestLogoutNamedAccount(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := installSavedNamed(t, r)
	installFakeTwitchID(t, r, idAnswer{}, idRevoked)

	run := runCLI(t, r, "logout", "--account", "work", "--config", missingConfig(t))

	if run.code != 0 || !strings.Contains(run.stdout, "account work") {
		t.Fatalf("exit %d stdout %q stderr %q, want 0 naming account work", run.code, run.stdout, run.stderr)
	}
	assertDeleted(t, store)
}

// SEC-027: `account remove NAME` revokes and deletes exactly as logout does.
func TestAccountRemoveRevokesThenDeletes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		revoke   idAnswer
		wantCode int
	}{
		{name: "revoked", revoke: idRevoked, wantCode: 0},
		{name: "revoke fails", revoke: idDown, wantCode: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRunner(t)
			store := installSavedNamed(t, r)
			fake := installFakeTwitchID(t, r, idAnswer{}, tt.revoke)

			run := runCLI(t, r, "account", "remove", "work")

			if run.code != tt.wantCode || len(fake.requests().revokes) != 1 {
				t.Fatalf("exit %d stdout %q stderr %q revokes %d, want %d after one revoke", run.code, run.stdout, run.stderr, len(fake.requests().revokes), tt.wantCode)
			}
			assertDeleted(t, store)
			assertNoTokens(t, run)
		})
	}
}
