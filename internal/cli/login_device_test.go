package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/auth"
	"github.com/worxbend/twi/internal/cli/parse"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/credentials"
	"github.com/worxbend/twi/internal/secret"
	"github.com/worxbend/twi/internal/storage"
	"github.com/worxbend/twi/internal/storage/storagetest"
)

type deviceLoginStub struct{ canceled bool }

func (*deviceLoginStub) BeginDevice(context.Context, auth.LoginRequest) (auth.DeviceChallenge, error) {
	return auth.DeviceChallenge{DeviceCode: secret.NewSecret("private-device"), UserCode: secret.NewSecret("USERCODE"), VerificationURI: "https://www.twitch.tv/activate?device-code=USERCODE"}, nil
}

func (f *deviceLoginStub) WaitDevice(ctx context.Context, request auth.LoginRequest, _ auth.DeviceChallenge) (auth.LoginResult, error) {
	if f.canceled {
		return auth.LoginResult{}, ctx.Err()
	}
	return auth.LoginResult{Identity: auth.Identity{UserID: "123", Login: "owner"}, Scopes: request.Scopes, Tokens: auth.TokenSet{AccessToken: secret.NewSecret("private-access"), RefreshToken: secret.NewSecret("private-refresh"), TokenType: "bearer", ExpiresAt: time.Now().Add(time.Hour), Scopes: request.Scopes}}, nil
}

func TestDeviceLoginStoresSelectedAccountAndPrintsOnlyUserChallenge(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := &storagetest.MemoryCredentialStore{}
	r.newNamedCredentialStore = func(name string) (credentials.Store, error) {
		if name != "validation" {
			t.Fatal(name)
		}
		return store, nil
	}
	r.newCredentialStore = func() (credentials.Store, error) { t.Fatal("named account fell back"); return nil, nil }
	r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceLoginStub{} }
	var stdout, stderr bytes.Buffer
	cfg := config.Config{}
	cfg.Twitch.ClientID = "client"
	cfg.Twitch.ClientSecret = "private-client"
	if code := r.deviceLoginAndSave(context.Background(), cfg, loginOptions{Timeout: time.Second, Capability: "chat-read", Account: "validation"}, &loginReporter{Stdout: &stdout, Stderr: &stderr, Flow: "device", Account: "validation"}); code != 0 {
		t.Fatal(code, stderr.String())
	}
	if len(store.SavedRecords()) != 1 || !strings.Contains(stdout.String(), "USERCODE") {
		t.Fatal("grant not stored or user code missing")
	}
	for _, secret := range []string{"private-device", "private-access", "private-refresh", "private-client"} {
		if strings.Contains(stdout.String()+stderr.String(), secret) {
			t.Fatal("secret leaked")
		}
	}
}

func TestDeviceLoginCanceledParentNeverSaves(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	store := &storagetest.MemoryCredentialStore{}
	r.newCredentialStore = func() (credentials.Store, error) { return store, nil }
	r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceLoginStub{canceled: true} }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := config.Config{}
	cfg.Twitch.ClientID = "client"
	var output bytes.Buffer
	if code := r.deviceLoginAndSave(ctx, cfg, loginOptions{Timeout: time.Second, Capability: "chat-read"}, &loginReporter{Stdout: &output, Stderr: &output, Flow: "device"}); code == 0 || len(store.SavedRecords()) != 0 {
		t.Fatal("canceled login saved tokens")
	}
}

// SEC-019: the storage error names the fix (for example the insecure mode
// and path); device login used to print a fixed line and drop it.
func TestDeviceLoginReportsRedactedStorageCause(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	setEnv(r, "TWI_TWITCH_CLIENT_ID=client")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=private-client")
	r.newCredentialStore = func() (credentials.Store, error) {
		return nil, fmt.Errorf("%w: credentials.json mode 0644; secret private-client", storage.ErrInsecureCredentialPermissions)
	}

	run := runCLI(t, r, "login", "--device", "--config", t.TempDir()+"/missing.toml")

	if run.code != 7 {
		t.Fatalf("Run returned %d, want 7; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"prepare credential storage", "insecure credential permissions", "credentials.json mode 0644"} {
		if !strings.Contains(run.stderr, want) {
			t.Fatalf("stderr missing %q: %q", want, run.stderr)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr, "private-client")
}

// SEC-019: device login writes begin, wait and save events to the debug log,
// with the device code, user code and tokens redacted. CLI-021: they carry
// browser login's event names, tagged "flow":"device".
func TestDeviceLoginLogsStepsWithoutSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	setEnv(r, "TWI_TWITCH_CLIENT_ID=client")
	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=private-client")
	installMemoryCredentialStore(r)
	r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { return &deviceLoginStub{} }
	logPath := filepath.Join(t.TempDir(), "debug.log")

	run := runCLI(t, r, "login", "--device", "--config", t.TempDir()+"/missing.toml", "--debug-log", "--debug-log-path", logPath)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"event":"cli.login.start","flow":"device"`,
		`"event":"cli.login.begin_succeeded","flow":"device"`,
		`"event":"cli.login.complete_succeeded","flow":"device"`,
		`"event":"cli.login.save_succeeded","flow":"device"`,
		`"event":"cli.login.complete","flow":"device"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("debug log missing %q:\n%s", want, data)
		}
	}
	assertOutputDoesNotContain(t, string(data), "private-device", "USERCODE", "private-access", "private-refresh", "private-client")
}

// CLI-021: a device dry run logs cli.login.complete, as a browser dry run does.
func TestDeviceLoginDryRunLogsComplete(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)
	logPath := filepath.Join(t.TempDir(), "debug.log")

	run := runCLI(t, r, "login", "--device", "--dry-run", "--config", t.TempDir()+"/missing.toml", "--debug-log", "--debug-log-path", logPath)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"event":"cli.login.complete","flow":"device","dry_run":true`; !strings.Contains(string(data), want) {
		t.Fatalf("debug log missing %q:\n%s", want, data)
	}
}

func TestDeviceFlagConflictAndDryRun(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	if _, err := parseLoginFlags([]string{"--device", "--redirect-uri", defaultLoginRedirectURI}, &stdout, &stderr); err == nil || parse.Exit(err) != exitUsage {
		t.Fatal("callback and device flags accepted")
	}
	r := newTestRunner(t)
	r.newDeviceLoginFlow = func() auth.DeviceLoginFlow { t.Fatal("dry-run attempted network"); return nil }
	r.newCredentialStore = func() (credentials.Store, error) { return nil, errors.New("must not access store") }
	stdout.Reset()
	stderr.Reset()
	if code := r.runLoginContext(context.Background(), invocation{args: []string{"--device", "--dry-run", "--capability", "chat-read", "--config", t.TempDir() + "/missing.toml"}, stdout: &stdout, stderr: &stderr}); code != 0 {
		t.Fatal(code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Device login") {
		t.Fatal(stdout.String())
	}
}

func TestLoginSuccessRedactsReflectedSecretsInScopeMetadata(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	result := auth.LoginResult{Identity: auth.Identity{Login: "owner"}, Scopes: []auth.Scope{"chat:read", "private-access"}, Tokens: auth.TokenSet{AccessToken: secret.NewSecret("private-access")}}
	printLoginSuccess(&output, result, result.Redactor(), "validation")
	if strings.Contains(output.String(), "private-access") || !strings.Contains(output.String(), "chat:read") {
		t.Fatal("scope metadata leaked a known secret")
	}
}
