package app

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// Test-only constructors and projections of the shell model. Production code
// builds models through newLiveModelWithClockAndOptions and
// newMockModelWithClock and renders through View. shellModel.chatRows lives
// in harness_test.go, beside the harness method that wraps it.

func newLiveModelWithClock(channel string, cfg config.Config, client livechat.Source, clock reveal.Clock) shellModel {
	return newLiveModelWithClockAndOptions(channel, cfg, client, clock, ClientOptions{})
}

// newTestShellModel builds a model through the production constructor, so a
// test gets the same invariants (channel set, row cache, lifetime) the shell
// relies on. Use it instead of a shellModel literal.
func newTestShellModel() shellModel {
	return newShellModel("chat", config.Default(), nil)
}

func newMockModel(channel string, cfg config.Config) shellModel {
	return newMockModelWithClock(channel, cfg, nil)
}

// chatArrived is one chat message delivered to Update. The live read batches
// messages; tests still deliver them one at a time.
func chatArrived(message twitch.ChatMessage) chatClientMessageMsg {
	return chatClientMessageMsg{message: message, ok: true}
}

// formatStatusMetrics renders the LIVE/REC telemetry segment of the status
// bar as one plain string. The status line itself styles statusMetricParts;
// this projection stays for tests that want the text.
func formatStatusMetrics(m shellModel, now time.Time, debugRecording bool) string {
	parts := statusMetricParts(m, now, debugRecording)
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		texts = append(texts, part.Text)
	}
	return strings.Join(texts, " ")
}

// documentedKeys reports every key form named in the table, for the coverage
// test that compares it against what Update actually handles.
func documentedKeys() map[string]bool {
	keys := make(map[string]bool, len(widget.KeyBindings)*2)
	for _, binding := range widget.KeyBindings {
		for key := range strings.SplitSeq(binding.Keys, "/") {
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			keys[key] = true
			// A digit range such as "1-4" documents each key in it; other
			// surfaces name them individually.
			if len(key) == 3 && key[1] == '-' && key[0] >= '0' && key[0] <= '9' && key[2] >= '0' && key[2] <= '9' {
				for digit := key[0]; digit <= key[2]; digit++ {
					keys[string(digit)] = true
				}
			}
		}
	}
	return keys
}
