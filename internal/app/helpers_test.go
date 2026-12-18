package app

import (
	"strings"
	"time"

	"github.com/worxbend/twi/internal/app/chrome"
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
	return newLiveModelWithClockAndOptions(channel, cfg.Shell(), client, clock, ClientOptions{})
}

// newTestShellModel builds a model through the production constructor, so a
// test gets the same invariants (channel set, row cache, lifetime) the shell
// relies on. Use it instead of a shellModel literal.
func newTestShellModel() shellModel {
	return newShellModel("chat", defaultShell(), nil)
}

func newMockModel(channel string, cfg config.Config) shellModel {
	return newMockModelWithClock(channel, cfg.Shell(), nil)
}

// chatArrived is one chat message delivered to Update. The live read batches
// messages; tests still deliver them one at a time.
func chatArrived(message twitch.ChatMessage) chatClientMessageMsg {
	return chatClientMessageMsg{message: message, ok: true}
}

// formatStatusMetrics is every status bar segment at now as one plain
// string, space-joined, so a test can ask for a figure without fixing the
// width the bar is drawn at.
func formatStatusMetrics(m shellModel, now time.Time, debugRecording bool) string {
	segments := chrome.StatusSegments(statusSnapshotAt(m, now, debugRecording), tokens(m))
	texts := make([]string, 0, len(segments))
	for _, segment := range segments {
		texts = append(texts, segment.Text())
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

// defaultShell is what a shell built from config.Default() reads: no config
// file, no flags and no environment.
func defaultShell() config.ShellSettings { return config.Default().Shell() }
