package bootstrap

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/paths"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

type readOnlyValidator func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error)

func (f readOnlyValidator) ValidateToken(ctx context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
	return f(ctx, c)
}

// Test adapters: each turns a closure into the producer port it names.
type resolveFunc func(context.Context, string) (string, error)
type sendFunc func(context.Context, producer.Request) (producer.Acknowledgement, error)
type permitFunc func(context.Context, string, string, producer.Role) error

func (f resolveFunc) Resolve(ctx context.Context, login string) (string, error) { return f(ctx, login) }
func (f sendFunc) Send(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
	return f(ctx, request)
}
func (f permitFunc) PermitRole(ctx context.Context, account, channel string, role producer.Role) error {
	return f(ctx, account, channel, role)
}

type transportAuth struct{}

func (transportAuth) ValidateIfDue(context.Context) error { return nil }
func (transportAuth) Refresh(context.Context) error       { return nil }
func (transportAuth) Identity() auth.TokenIdentity {
	return auth.TokenIdentity{UserID: "sender", Login: "bot"}
}

// describedStore is a memory store that names its location, as the file
// store does.
type describedStore struct {
	*storagetest.MemoryCredentialStore
	location string
}

func (s describedStore) Label() string    { return "test store" }
func (s describedStore) Location() string { return s.location }

// testEnv is an environment whose state directory is private to t, so tests
// that take refresh locks or send permits run in parallel.
func testEnv(t *testing.T) paths.Env {
	t.Helper()
	return paths.FromEnviron([]string{"XDG_STATE_HOME=" + t.TempDir()})
}

// testState is the local state over testEnv.
func testState(t *testing.T) wiring {
	t.Helper()
	return newWiring(testEnv(t))
}

// writeHelixError fails a fake Helix request as Twitch does: the status and
// a JSON error body. The body matters. The adapters' clients use
// http.DefaultTransport, which puts a connection back in its idle pool
// before it hands over a response that has no body, and every
// httptest.Server.Close in a parallel test closes that pool's idle
// connections. The request then fails with "CloseIdleConnections called".
func writeHelixError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":%q,"status":%d,"message":"fixture"}`, http.StatusText(status), status)
}

// privateEnviron is a fresh HOME with its XDG directories, plus extra.
func privateEnviron(t *testing.T, extra ...string) []string {
	t.Helper()
	home := t.TempDir()
	return append([]string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".state"),
	}, extra...)
}

// cliResult is the exit code and output of one command run through cli.
type cliResult struct {
	code           int
	stdout, stderr string
}

// runCLI runs args through cli over deps in environ.
func runCLI(t *testing.T, deps cli.Dependencies, environ []string, args ...string) cliResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	process := cli.Process{Args: args, Environ: environ, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr}
	code := cli.New(deps).RunContext(context.Background(), process)
	return cliResult{code: code, stdout: stdout.String(), stderr: stderr.String()}
}
