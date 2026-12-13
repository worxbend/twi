package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/twitch/irc"
)

// The default store is the credential file of the runner's environment;
// lock keys name it, so a refresh and a login of it share one lock.
func TestOpenCredentialStoreOpensTheDefaultFile(t *testing.T) {
	t.Parallel()
	env := paths.FromEnviron(privateEnviron(t))
	store, err := openCredentialStore(env, "")
	if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential files unsupported on this platform: %v", err)
	}
	if err != nil {
		t.Fatalf("openCredentialStore returned error: %v", err)
	}
	want, err := env.CredentialFile()
	if err != nil {
		t.Fatal(err)
	}
	if got := credentials.LockKey(store); got != "store:"+want {
		t.Fatalf("default store lock key = %q, want the credential file %q", got, want)
	}
}

// Dependencies open and list the named account stores under the runner's
// environment: `twi account list` and `show` read what a login saved.
func TestDependenciesListAndShowNamedAccounts(t *testing.T) {
	t.Parallel()
	environ := privateEnviron(t)
	store, err := openCredentialStore(paths.FromEnviron(environ), "work")
	if errors.Is(err, storage.ErrUnsupportedCredentialFilePlatform) {
		t.Skipf("credential files unsupported on this platform: %v", err)
	}
	if err != nil {
		t.Fatalf("openCredentialStore returned error: %v", err)
	}
	saved := auth.SavedCredential{Login: "viewer", UserID: "42", AccessToken: secret.NewSecret("work-access-secret")}
	if err := store.SaveCredentials(context.Background(), saved); err != nil {
		t.Fatal(err)
	}

	list := runCLI(t, Dependencies(environ), environ, "account", "list")
	show := runCLI(t, Dependencies(environ), environ, "account", "show", "work")

	if list.code != 0 || list.stdout != "work\n" {
		t.Fatalf("account list = %d %q (stderr %q), want work", list.code, list.stdout, list.stderr)
	}
	if show.code != 0 || !strings.Contains(show.stdout, `"Login":"viewer"`) {
		t.Fatalf("account show = %d %q (stderr %q), want the saved login", show.code, show.stdout, show.stderr)
	}
	if strings.Contains(list.stdout+show.stdout+show.stderr, "work-access-secret") {
		t.Fatal("account output leaked the saved token")
	}
}

func TestAdapterFactoriesReturnUntypedNilOnError(t *testing.T) {
	t.Parallel()
	store, err := openCredentialStore(paths.FromEnviron(privateEnviron(t)), "-invalid")
	if err == nil || store != nil {
		t.Fatalf("openCredentialStore(-invalid) = (%#v, %v), want untyped nil interface and error", store, err)
	}
	client, err := newIRCClient(irc.Config{})
	if err == nil || client != nil {
		t.Fatalf("newIRCClient(empty) = (%#v, %v), want untyped nil interface and error", client, err)
	}
}
