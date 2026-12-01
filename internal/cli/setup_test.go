package cli

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/cli/account"
	"github.com/worxbend/twi/internal/config"
)

func newTestSetupWizard(input string, stdout io.Writer) account.Wizard {
	return account.NewWizard(bufio.NewReader(strings.NewReader(input)), stdout)
}

func TestSetupWizardRedactsConfigPath(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	wizard := newTestSetupWizard("", &out)
	cfg := config.Config{Path: "/tmp/oauth:path-secret/config.toml"}

	_, err := wizard.Run(&cfg, account.CredentialSkip)

	if !errors.Is(err, io.EOF) {
		t.Fatalf("Run error = %v, want io.EOF", err)
	}
	if strings.Contains(out.String(), "path-secret") {
		t.Fatalf("wizard printed the raw config path:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Config file: [redacted]") {
		t.Fatalf("wizard output missing redacted config path:\n%s", out.String())
	}
}

// SEC-022: the wizard normalises channels like the rest of twi and re-prompts
// on a name that is not a valid Twitch login instead of saving it.
func TestSetupWizardPromptChannels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		current     []string
		input       string
		want        []string
		wantPrompts int
		wantInvalid string
	}{
		{name: "invalid entry re-prompts", input: " #beta, Bad Name!\n #beta\n", want: []string{"beta"}, wantPrompts: 2, wantInvalid: `"Bad Name!"`},
		{name: "trims before stripping hash", current: []string{" #beta"}, input: "\n", want: []string{"beta"}, wantPrompts: 1},
		{name: "keeps case and drops blank entries", input: "#One, two,\n", want: []string{"One", "two"}, wantPrompts: 1},
		{name: "invalid default re-prompts", current: []string{"bad name"}, input: "\ngamma\n", want: []string{"gamma"}, wantPrompts: 2, wantInvalid: `"bad name"`},
		{name: "empty default stays empty", input: "\n", want: []string{}, wantPrompts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			wizard := newTestSetupWizard(tt.input, &out)

			got, err := wizard.PromptChannels("Default channels", tt.current)

			if err != nil {
				t.Fatalf("promptChannels error = %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("promptChannels = %q, want %q", got, tt.want)
			}
			if prompts := strings.Count(out.String(), "Default channels ["); prompts != tt.wantPrompts {
				t.Fatalf("prompts = %d, want %d:\n%s", prompts, tt.wantPrompts, out.String())
			}
			if tt.wantInvalid != "" && !strings.Contains(out.String(), "Invalid channel "+tt.wantInvalid) {
				t.Fatalf("output missing invalid-channel notice for %s:\n%s", tt.wantInvalid, out.String())
			}
		})
	}
}

func TestSetupWizardPromptChannelsRedactsInvalidInput(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	wizard := newTestSetupWizard("oauth:echo-secret\nbeta\n", &out)

	got, err := wizard.PromptChannels("Default channels", nil)

	if err != nil {
		t.Fatalf("promptChannels error = %v", err)
	}
	if !slices.Equal(got, []string{"beta"}) {
		t.Fatalf("promptChannels = %q, want [beta]", got)
	}
	if strings.Contains(out.String(), "echo-secret") {
		t.Fatalf("invalid-channel notice echoed a secret-looking value:\n%s", out.String())
	}
	if !strings.Contains(out.String(), `Invalid channel "[redacted]"`) {
		t.Fatalf("output missing redacted invalid-channel notice:\n%s", out.String())
	}
}

// T-184: --non-interactive skips the wizard, so channels read from the config
// file must pass the same twitch.ParseChannel check before they are saved.
func TestSetupNonInteractiveRejectsInvalidConfigChannels(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		channels   string
		wantStderr string
		secret     string
	}{
		{name: "invalid login", channels: "beta,Bad Name!", wantStderr: `default channel "Bad Name!" is not a valid Twitch login`},
		{name: "secret-looking value is redacted", channels: "oauth:file-secret", wantStderr: "setup config: ", secret: "file-secret"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			original := "default_channels = \"" + tt.channels + "\"\n"
			if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
				t.Fatalf("WriteFile returned error: %v", err)
			}

			run := runCLI(t, newTestRunner(t), "setup", "--config", cfgPath, "--non-interactive")

			if run.code != 2 {
				t.Fatalf("Run returned %d, want 2; stderr=%q", run.code, run.stderr)
			}
			if !strings.Contains(run.stderr, tt.wantStderr) {
				t.Fatalf("stderr = %q, want it to contain %q", run.stderr, tt.wantStderr)
			}
			if tt.secret != "" && strings.Contains(run.stderr, tt.secret) {
				t.Fatalf("stderr echoed a secret-looking channel: %q", run.stderr)
			}
			data, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatalf("ReadFile returned error: %v", err)
			}
			if string(data) != original {
				t.Fatalf("setup rewrote the config despite the invalid channel:\n%s", data)
			}
		})
	}
}

func TestSetupNonInteractiveNormalizesConfigChannels(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("default_channels = \" #beta, gamma,\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	run := runCLI(t, newTestRunner(t), "setup", "--config", cfgPath, "--non-interactive")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !strings.Contains(string(data), `default_channels = "beta,gamma"`) {
		t.Fatalf("setup config missing normalized channels:\n%s", data)
	}
}

func TestSetupWizardPromptChannelsReturnsEOF(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	wizard := newTestSetupWizard("Bad Name!\n", &out)

	_, err := wizard.PromptChannels("Default channels", nil)

	if !errors.Is(err, io.EOF) {
		t.Fatalf("promptChannels error = %v, want io.EOF after an invalid answer", err)
	}
}

func TestSetupHelp(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	run := runCLI(t, r, "setup", "--help")

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	for _, want := range []string{"twi setup", "non-secret", "--non-interactive", "--login-dry-run", "credential store"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("setup help output missing %q: %q", want, run.stdout)
		}
	}
	if run.stderr != "" {
		t.Fatalf("stderr = %q, want empty", run.stderr)
	}
}

func TestSetupNonInteractiveWritesConfigAndRunsLoginDryRunWithoutSecrets(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	setEnv(r, "TWI_TWITCH_OAUTH_TOKEN=oauth:setup-access-secret")
	setEnv(r, "TWI_TWITCH_REFRESH_TOKEN=setup-refresh-secret")
	path := filepath.Join(t.TempDir(), "config.toml?state=setup-path-secret")

	run := runCLI(t, r,
		"setup",
		"--config", path,
		"--non-interactive",
		"--username", "viewer",
		"--client-id", "client-id",
		"--channel", "one",
		"--channel", "#two",
		"--enable-mouse=false",
		"--avatar-mode", "off",
		"--animation-mode", "reduced",
		"--login-dry-run",
	)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	if !strings.Contains(run.stdout, "Updated non-secret config: [redacted]") || !strings.Contains(run.stdout, "Twitch OAuth login dry run") {
		t.Fatalf("setup output missing config update or login dry run:\n%s", run.stdout)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	configOutput := string(data)
	for _, want := range []string{
		`twitch_username = "viewer"`,
		`twitch_client_id = "client-id"`,
		`default_channels = "one,two"`,
		`enable_mouse = false`,
		`avatar_mode = "off"`,
		`animation_mode = "reduced"`,
	} {
		if !strings.Contains(configOutput, want) {
			t.Fatalf("setup config missing %q:\n%s", want, configOutput)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr+configOutput,
		"client-secret", "setup-access-secret", "setup-refresh-secret", "setup-path-secret", "oauth:setup-access-secret", "twitch_client_secret", "twitch_oauth_token", "twitch_refresh_token")
}

func TestSetupRejectsUnsupportedAnimationMode(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	path := filepath.Join(t.TempDir(), "config.toml")

	run := runCLI(t, r,
		"setup",
		"--config", path,
		"--non-interactive",
		"--username", "viewer",
		"--channel", "one",
		"--animation-mode", "expressive",
	)

	if run.code != 2 {
		t.Fatalf("Run returned %d, want 2; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "animation mode must be one of: off, reduced, fast") {
		t.Fatalf("stderr = %q, want supported animation mode list", run.stderr)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config file stat error = %v, want not exist", err)
	}
}

func TestSetupNonInteractiveRejectsUnsupportedExistingMode(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(strings.Join([]string{
		`twitch_username = "viewer"`,
		`default_channels = "one"`,
		`animation_mode = "expressive"`,
	}, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	run := runCLI(t, r,
		"setup",
		"--config", path,
		"--non-interactive",
		"--client-id", "client-id",
	)

	if run.code != 2 {
		t.Fatalf("Run returned %d, want 2; stdout=%q stderr=%q", run.code, run.stdout, run.stderr)
	}
	if !strings.Contains(run.stderr, "setup config: animation mode must be one of: off, reduced, fast") {
		t.Fatalf("stderr = %q, want supported animation mode list", run.stderr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !strings.Contains(string(data), `animation_mode = "expressive"`) {
		t.Fatalf("config was unexpectedly rewritten:\n%s", string(data))
	}
}

func TestSetupWizardPromptsAndRunsFakeLoginHandoff(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	setEnv(r, "TWI_TWITCH_CLIENT_SECRET=client-secret")
	path := filepath.Join(t.TempDir(), "config.toml")

	input := strings.Join([]string{
		"viewer",
		"client-id",
		"#one, two",
		"initials",
		"reduced",
		"n",
		"login",
	}, "\n") + "\n"

	credentialStore := installMemoryCredentialStore(r)
	login := installFakeLogin(t, r,
		withAuthorizationURL("https://auth.example/authorize?client_id=client-id&state=state-secret"),
		expiringIn(time.Minute),
	)
	login.flow.QueueComplete(fakeLoginSuccess("oauth:access-secret", "refresh-secret"), nil)

	run := runCLIWithInput(t, r, input, "setup", "--config", path)

	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q stdout=%q", run.code, run.stderr, run.stdout)
	}
	for _, want := range []string{"Twitch username", "Twitch app client ID", "Default channels", "Avatar mode", "Credential setup", "Starting login handoff", "Login succeeded for Twitch user: viewer"} {
		if !strings.Contains(run.stdout, want) {
			t.Fatalf("setup wizard output missing %q:\n%s", want, run.stdout)
		}
	}
	requests := login.flow.BeginRequests()
	if len(requests) != 1 {
		t.Fatalf("begin requests = %d, want 1", len(requests))
	}
	if requests[0].ClientID != "client-id" || requests[0].ClientSecret.Reveal() != "client-secret" {
		t.Fatalf("begin request config = %#v, want setup client ID and env client secret", requests[0])
	}
	saves := credentialStore.SavedRecords()
	if len(saves) != 1 || saves[0].AccessToken.Reveal() != "oauth:access-secret" || saves[0].RefreshToken.Reveal() != "refresh-secret" {
		t.Fatalf("saved records = %#v, want fake login tokens saved", saves)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	configOutput := string(data)
	for _, want := range []string{`twitch_username = "viewer"`, `twitch_client_id = "client-id"`, `default_channels = "one,two"`, `avatar_mode = "initials"`} {
		if !strings.Contains(configOutput, want) {
			t.Fatalf("setup config missing %q:\n%s", want, configOutput)
		}
	}
	assertOutputDoesNotContain(t, run.stdout+run.stderr+configOutput,
		"client-secret", "state-secret", "callback-code", "oauth:access-secret", "access-secret", "refresh-secret", "https://auth.example")
}

// A bare "help" only asks for usage in leading position; as a flag value it
// is ordinary data.
func TestSetupUsernameHelpIsNotAHelpRequest(t *testing.T) {
	t.Parallel()
	r := newTestRunner(t)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	run := runCLI(t, r,
		"setup", "--config", cfgPath, "--non-interactive", "--username", "help",
	)
	if run.code != 0 {
		t.Fatalf("Run returned %d, want 0; stderr=%q", run.code, run.stderr)
	}
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("ReadFile returned error: %v", err)
	}
	if !strings.Contains(string(data), `twitch_username = "help"`) {
		t.Fatalf("setup config missing username help:\n%s", data)
	}
}
