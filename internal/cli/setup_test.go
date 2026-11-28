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

	"github.com/worxbend/twi/internal/config"
)

func newTestSetupWizard(input string, stdout io.Writer) setupWizard {
	return setupWizard{reader: bufio.NewReader(strings.NewReader(input)), stdout: stdout}
}

func TestSetupWizardRedactsConfigPath(t *testing.T) {
	var out strings.Builder
	wizard := newTestSetupWizard("", &out)
	cfg := config.Config{Path: "/tmp/oauth:path-secret/config.toml"}

	_, err := wizard.Run(&cfg, setupCredentialSkip)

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

			got, err := wizard.promptChannels("Default channels", tt.current)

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
	var out strings.Builder
	wizard := newTestSetupWizard("oauth:echo-secret\nbeta\n", &out)

	got, err := wizard.promptChannels("Default channels", nil)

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
			clearTWIEnv(t)
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			original := "default_channels = \"" + tt.channels + "\"\n"
			if err := os.WriteFile(cfgPath, []byte(original), 0o600); err != nil {
				t.Fatalf("WriteFile returned error: %v", err)
			}

			run := runCLI(t, newRunner(), "setup", "--config", cfgPath, "--non-interactive")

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
	clearTWIEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("default_channels = \" #beta, gamma,\"\n"), 0o600); err != nil {
		t.Fatalf("WriteFile returned error: %v", err)
	}

	run := runCLI(t, newRunner(), "setup", "--config", cfgPath, "--non-interactive")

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
	var out strings.Builder
	wizard := newTestSetupWizard("Bad Name!\n", &out)

	_, err := wizard.promptChannels("Default channels", nil)

	if !errors.Is(err, io.EOF) {
		t.Fatalf("promptChannels error = %v, want io.EOF after an invalid answer", err)
	}
}
