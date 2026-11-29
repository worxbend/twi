package bootstrap

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli"
	"github.com/worxbend/twi/internal/producer"
	"github.com/worxbend/twi/internal/sendquota"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

type readOnlyValidator func(context.Context, auth.TokenCredentials) (auth.TokenValidationResult, error)

func (f readOnlyValidator) ValidateToken(ctx context.Context, c auth.TokenCredentials) (auth.TokenValidationResult, error) {
	return f(ctx, c)
}

// Test adapters: each turns a closure into the producer port it names.
type resolveFunc func(context.Context, string) (string, error)
type sendFunc func(context.Context, producer.Request) (producer.Acknowledgement, error)
type permitFunc func(context.Context, string, string, sendquota.Role) error

func (f resolveFunc) Resolve(ctx context.Context, login string) (string, error) { return f(ctx, login) }
func (f sendFunc) Send(ctx context.Context, request producer.Request) (producer.Acknowledgement, error) {
	return f(ctx, request)
}
func (f permitFunc) PermitRole(ctx context.Context, account, channel string, role sendquota.Role) error {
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

// cliResult is the exit code and output of one command run through cli.
type cliResult struct {
	code           int
	stdout, stderr string
}

// runCLI runs args through cli over deps in a private environment, a fresh
// HOME with its XDG directories, plus environ.
func runCLI(t *testing.T, deps cli.Dependencies, environ []string, args ...string) cliResult {
	t.Helper()
	home := t.TempDir()
	process := cli.Process{Args: args, Stdin: strings.NewReader(""), Environ: append([]string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".state"),
	}, environ...)}
	var stdout, stderr bytes.Buffer
	process.Stdout, process.Stderr = &stdout, &stderr
	code := cli.New(deps).RunContext(context.Background(), process)
	return cliResult{code: code, stdout: stdout.String(), stderr: stderr.String()}
}
