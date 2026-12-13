package cli

import (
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
	irc := producerOptions{producerAuth: producerAuth{transport: automation.TransportIRC}, producerInput: producerInput{inputFormat: "lines", action: true}}
	jsonl := producerOptions{producerAuth: producerAuth{transport: automation.TransportHelix}, producerInput: producerInput{inputFormat: "jsonl"}, dataOptions: dataOptions{channels: parse.StringList{"alpha"}}}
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
