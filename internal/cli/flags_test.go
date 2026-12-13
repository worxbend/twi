package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/account"
	"github.com/worxbend/twi/internal/cli/parse"
)

// --channel and --channels accumulate into one list, so a comma-separated
// batch and repeated single flags can be mixed freely.
func TestChatChannelFlagsAccumulateAndSplitCommas(t *testing.T) {
	t.Parallel()
	var channels []string
	flags := parse.ChannelList(&channels)
	for _, value := range []string{"one", "#two,three", " four "} {
		if err := flags.Set(value); err != nil {
			t.Fatalf("Set(%q) error = %v", value, err)
		}
	}
	if got, want := flags.String(), "one,two,three,four"; got != want {
		t.Fatalf("channels = %q, want %q", got, want)
	}
	if err := flags.Set(" , "); err == nil {
		t.Fatal("Set(\" , \") error = nil, want an empty-channel error")
	}
}

// channelListResult is how a channel-list path ended: the channels it kept,
// or the text of the error it reported.
func channelListResult(channels []string, err error) string {
	if err != nil {
		return "error: " + err.Error()
	}
	return fmt.Sprintf("%q", channels)
}

// firstLine is the first line of s: the error line of a flag failure, before
// the usage text the flag package prints after it.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// channelListPaths are the ways a channel list enters twi (CLI-032): chat and
// setup flags, data-command flags, the setup wizard and its non-interactive
// config check, and a JSONL producer record.
var channelListPaths = map[string]func(t *testing.T, value string) string{
	"chat --channel": func(t *testing.T, value string) string {
		var stderr bytes.Buffer
		opts, err := parseChatFlags([]string{"--channel", value}, io.Discard, &stderr)
		if err != nil {
			return "error: " + firstLine(stderr.String())
		}
		return channelListResult(opts.channels, nil)
	},
	"setup --channels": func(t *testing.T, value string) string {
		var stderr bytes.Buffer
		opts, err := account.ParseSetupFlags([]string{"--channels", value}, io.Discard, &stderr)
		if err != nil {
			return "error: " + firstLine(stderr.String())
		}
		return channelListResult(opts.Channels(), nil)
	},
	"data --channel": func(t *testing.T, value string) string {
		return parseDataChannels(t, "--channel", value)
	},
	"data --channels": func(t *testing.T, value string) string {
		return parseDataChannels(t, "--channels", value)
	},
	"setup wizard": func(t *testing.T, value string) string {
		var out strings.Builder
		channels, err := newTestSetupWizard(value+"\n", &out).PromptChannels("Default channels", nil)
		if _, notice, found := strings.Cut(out.String(), "Invalid channel"); found {
			return "reprompt: Invalid channel" + firstLine(notice)
		}
		return channelListResult(channels, err)
	},
	"setup config": func(t *testing.T, value string) string {
		return channelListResult(account.ValidateChannels(strings.Split(value, ",")))
	},
	"produce JSONL record": func(t *testing.T, value string) string {
		o := producerOptions{producerAuth: producerAuth{transport: automation.TransportHelix}, producerInput: producerInput{inputFormat: "jsonl"}}
		record, err := json.Marshal(automation.ProducerInput{Channel: value, Text: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		_, channels, err := validateProducerInput(record, o)
		return channelListResult(channels, err)
	},
}

// parseDataChannels runs value through the data-command flags and their
// validation, which every data command shares.
func parseDataChannels(t *testing.T, flagName, value string) string {
	t.Helper()
	var o dataOptions
	fs := flag.NewFlagSet("data", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addDataFlags(fs, &o, false)
	if err := fs.Parse([]string{flagName, value}); err != nil {
		t.Fatalf("parse %s %q: %v", flagName, value, err)
	}
	return channelListResult(o.channels, validateDataOptions(&o))
}

// TestChannelListPathsPinTheirRules pins what each channel-list path does
// with the same inputs (CLI-032), so sharing one parser keeps every result,
// error text and re-prompt.
func TestChannelListPathsPinTheirRules(t *testing.T) {
	t.Parallel()
	const invalid = "error: invalid channel login"
	want := map[string]map[string]string{
		"a,b": {
			"chat --channel": `["a" "b"]`, "setup --channels": `["a" "b"]`,
			"data --channel": invalid, "data --channels": `["a" "b"]`,
			"setup wizard": `["a" "b"]`, "setup config": `["a" "b"]`,
			"produce JSONL record": invalid,
		},
		"#A": {
			"chat --channel": `["A"]`, "setup --channels": `["A"]`,
			"data --channel": `["a"]`, "data --channels": `["a"]`,
			"setup wizard": `["A"]`, "setup config": `["A"]`,
			"produce JSONL record": `["a"]`,
		},
		" b ": {
			"chat --channel": `["b"]`, "setup --channels": `["b"]`,
			"data --channel": `["b"]`, "data --channels": `["b"]`,
			"setup wizard": `["b"]`, "setup config": `["b"]`,
			"produce JSONL record": `["b"]`,
		},
		"a,A,a": {
			"chat --channel": `["a"]`, "setup --channels": `["a"]`,
			"data --channel": invalid, "data --channels": `["a"]`,
			"setup wizard": `["a"]`, "setup config": `["a"]`,
			"produce JSONL record": invalid,
		},
		"bad name!": {
			"chat --channel":       `error: invalid value "bad name!" for flag -channel: invalid channel login`,
			"setup --channels":     `error: invalid value "bad name!" for flag -channels: invalid channel login`,
			"data --channel":       invalid,
			"data --channels":      invalid,
			"setup wizard":         `reprompt: Invalid channel "bad name!". Enter Twitch logins separated by commas.`,
			"setup config":         `error: default channel "bad name!" is not a valid Twitch login`,
			"produce JSONL record": invalid,
		},
		"": {
			"chat --channel":       `error: invalid value "" for flag -channel: channel cannot be empty`,
			"setup --channels":     `error: invalid value "" for flag -channels: channel cannot be empty`,
			"data --channel":       invalid,
			"data --channels":      invalid,
			"setup wizard":         `[]`,
			"setup config":         `[]`,
			"produce JSONL record": "error: JSONL requires channel or one default channel",
		},
	}
	for value, byPath := range want {
		for path, wantResult := range byPath {
			t.Run(fmt.Sprintf("%s/%q", path, value), func(t *testing.T) {
				t.Parallel()
				if got := channelListPaths[path](t, value); got != wantResult {
					t.Fatalf("%s %q = %s, want %s", path, value, got, wantResult)
				}
			})
		}
	}
}

// TestChannelFlagErrorsAreUsageErrors pins the exit code and first stderr
// line of an invalid or empty channel flag on the commands that check it
// while parsing (CLI-032).
func TestChannelFlagErrorsAreUsageErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{name: "chat invalid", args: []string{"chat", "--channel", "bad name!"}, want: `invalid value "bad name!" for flag -channel: invalid channel login`},
		{name: "chat empty", args: []string{"chat", "--channels", " , "}, want: `invalid value " , " for flag -channels: channel cannot be empty`},
		{name: "setup invalid", args: []string{"setup", "--non-interactive", "--channel", "bad name!"}, want: `invalid value "bad name!" for flag -channel: invalid channel login`},
		{name: "setup empty", args: []string{"setup", "--non-interactive", "--channel", ""}, want: `invalid value "" for flag -channel: channel cannot be empty`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := runCLI(t, newTestRunner(t), tt.args...)
			if run.code != int(exitUsage) || firstLine(run.stderr) != tt.want {
				t.Fatalf("exit %d, stderr %q; want exit %d, first line %q", run.code, run.stderr, exitUsage, tt.want)
			}
		})
	}
}
