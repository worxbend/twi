package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/cli/parse"
)

// TestValidateProducerInputPinsItsMessages pins the record rules of
// validateProducerInput and their wording (CLI-012): each invalid record
// fails with the message receipts and diagnostics show, and a valid JSONL
// channel comes back canonical. The action, reply and text rules are
// producer.ValidateMessage's, with its wording and order (was the CLI's own
// "IRC action exceeds 491 characters including required framing" and
// "invalid record identifier" for a reply, checked after the text).
func TestValidateProducerInputPinsItsMessages(t *testing.T) {
	t.Parallel()
	irc := producerOptions{transport: automation.TransportIRC, inputFormat: "lines", action: true}
	jsonl := producerOptions{transport: automation.TransportHelix, inputFormat: "jsonl", Channels: parse.StringList{"alpha"}}
	for _, tt := range []struct {
		name, raw    string
		o            producerOptions
		wantErr      string
		wantChannels []string
	}{
		{name: "action over the framed limit", raw: strings.Repeat("a", 492), o: irc, wantErr: "IRC action exceeds 491-character framed limit"},
		{name: "action at the framed limit", raw: strings.Repeat("a", 491), o: irc},
		{name: "action without IRC", raw: `{"text":"hi","action":true}`, o: jsonl, wantErr: "action messages require explicit --transport irc"},
		{name: "oversized reply", raw: `{"text":"hi","reply_to_message_id":"` + strings.Repeat("r", 513) + `"}`, o: jsonl, wantErr: "invalid reply identifier"},
		{name: "control in client ID", raw: `{"text":"hi","client_id":"a\u0007b"}`, o: jsonl, wantErr: "invalid record identifier"},
		{name: "control in text", raw: `{"text":"a\u0007b"}`, o: jsonl, wantErr: "message contains forbidden control"},
		{name: "bad reply before empty text", raw: `{"text":" ","reply_to_message_id":"a\u0007b"}`, o: jsonl, wantErr: "invalid reply identifier"},
		{name: "invalid channel", raw: `{"channel":"bad name!","text":"hi"}`, o: jsonl, wantErr: "invalid channel login"},
		{name: "channel outside the allowlist", raw: `{"channel":"#Beta","text":"hi"}`, o: jsonl, wantErr: "record channel outside allowlist"},
		{name: "allowed channel is canonical", raw: `{"channel":" #Alpha ","text":"hi"}`, o: jsonl, wantChannels: []string{"alpha"}},
		{name: "default channel", raw: `{"text":"hi"}`, o: jsonl, wantChannels: []string{"alpha"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, channels, err := validateProducerInput([]byte(tt.raw), tt.o)

			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || tt.wantChannels != nil && !slices.Equal(channels, tt.wantChannels) {
				t.Fatalf("validateProducerInput = %v, %v; want channels %v", channels, err, tt.wantChannels)
			}
		})
	}
}

func TestDeliveryOpenDiagnosticCodeMapsNonAuthOutcomes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		code exitCode
		want string
	}{
		{exitAuth, "auth_failed"},
		{exitLocalIO, "credentials_error"},
		{exitUnavailable, "connection_failed"},
	} {
		if got := deliveryOpenDiagnosticCode(tt.code); got != tt.want {
			t.Errorf("deliveryOpenDiagnosticCode(%v) = %q, want %q", tt.code, got, tt.want)
		}
	}
}

// TestProduceModeFlagsNameTheFlag pins one invalid_arguments diagnostic per
// mode flag, written after parsing in the --diagnostic-format the command
// line chose, naming the flag and its words (GAP2-8).
func TestProduceModeFlagsNameTheFlag(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ flag, want string }{
		{"--transport", "--transport must be helix or irc"},
		{"--auth", "--auth must be user or app"},
		{"--input-format", "--input-format must be lines or jsonl"},
		{"--delimiter", "--delimiter must be newline or nul"},
		{"--on-error", "--on-error must be stop or continue"},
		{"--rate-limit", "--rate-limit must be wait or fail"},
	} {
		t.Run(tt.flag, func(t *testing.T) {
			t.Parallel()
			run := runCLI(t, newTestRunner(t), "produce", "-t", "alpha", "-m", "hi", "--dry-run", "--diagnostic-format", "jsonl", tt.flag, "bogus")

			var diagnostic automation.Diagnostic
			lines := bytes.Split(bytes.TrimSpace([]byte(run.stderr)), []byte("\n"))
			if err := json.Unmarshal(lines[0], &diagnostic); err != nil || len(lines) != 1 {
				t.Fatalf("stderr = %q, want one JSONL diagnostic (%v)", run.stderr, err)
			}
			if run.code != 2 || run.stdout != "" || diagnostic.Code != "invalid_arguments" || diagnostic.Message != tt.want {
				t.Fatalf("exit %d, stdout %q, diagnostic %+v; want exit 2 and invalid_arguments %q", run.code, run.stdout, diagnostic, tt.want)
			}
		})
	}
	run := runCLI(t, newTestRunner(t), "produce", "-t", "alpha", "-m", "hi", "--dry-run", "--auth", "app", "--sender", "bot", "--shared-chat", "bogus")
	if want := "invalid_arguments: --shared-chat must be source or all\n"; run.code != 2 || run.stderr != want {
		t.Fatalf("exit %d, stderr %q; want exit 2 and %q", run.code, run.stderr, want)
	}
}

// The mode flags default to their constants, and an app-token send reaches
// the source channel's chat only.
func TestProduceModeFlagDefaults(t *testing.T) {
	t.Parallel()
	o, err := parseProducer([]string{"-t", "alpha", "-m", "hi"}, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if o.authMode != automation.AuthorizationUser || o.rate != RateWait || o.inputFormat != InputLines ||
		o.delimiter != DelimiterNewline || o.onError != OnErrorStop || o.deliverySettings().ForSourceOnly() != nil {
		t.Fatalf("defaults = %+v", o)
	}
	app, err := parseProducer([]string{"-t", "alpha", "-m", "hi", "--auth", "app", "--sender", "bot"}, io.Discard, io.Discard)
	if err != nil || app.sharedChat != SharedChatSource || !*app.deliverySettings().ForSourceOnly() {
		t.Fatalf("app defaults = %+v, %v", app, err)
	}
}
