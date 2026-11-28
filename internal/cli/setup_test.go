package cli

import (
	"bufio"
	"errors"
	"io"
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

func TestSetupWizardPromptChannelsReturnsEOF(t *testing.T) {
	var out strings.Builder
	wizard := newTestSetupWizard("Bad Name!\n", &out)

	_, err := wizard.promptChannels("Default channels", nil)

	if !errors.Is(err, io.EOF) {
		t.Fatalf("promptChannels error = %v, want io.EOF after an invalid answer", err)
	}
}
