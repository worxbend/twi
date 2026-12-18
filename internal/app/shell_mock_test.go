package app

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
)

func TestRunMockRendersInitialShellForNonInteractiveOutput(t *testing.T) {
	cfg := config.Default()
	cfg.Chat.DefaultChannels = []string{"example"}

	var out bytes.Buffer
	if err := RunMockWithOptions(&out, cfg.Shell(), ClientOptions{}); err != nil {
		t.Fatalf("RunMockWithOptions returned error: %v", err)
	}

	view := out.String()
	if strings.Contains(view, "\x1b") {
		t.Fatal("noninteractive output includes terminal escapes")
	}
	for _, want := range []string{
		"#example",
		"connected",
		"Mock chat is ready in the Bubble Tea shell.",
		"[TB]",
		"Message #example",
		"q quit",
		"no network",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("initial view missing %q:\n%s", want, view)
		}
	}
	// ctrl+c still quits, but the footer names one quit key.
	if strings.Contains(view, "ctrl+c quit") {
		t.Fatalf("footer names quit twice:\n%s", view)
	}
	if strings.Contains(view, "Run without --mock") {
		t.Fatalf("initial view still contains old static snapshot text:\n%s", view)
	}
}

func TestMockShellQuitsOnQAndCtrlC(t *testing.T) {
	model := newMockModel("example", config.Default())

	for name, msg := range map[string]tea.KeyPressMsg{
		"q":      {Text: string([]rune{'q'})},
		"ctrl+c": {Code: 'c', Mod: tea.ModCtrl},
	} {
		t.Run(name, func(t *testing.T) {
			_, cmd := model.Update(msg)
			if cmd == nil {
				t.Fatal("Update returned nil command, want tea.Quit")
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatalf("Update command produced %T, want tea.QuitMsg", cmd())
			}
		})
	}
}

func TestMockShellWindowSizeKeepsViewWithinHeight(t *testing.T) {
	model := newMockModel("example", config.Default())

	updated, _ := model.Update(tea.WindowSizeMsg{Width: 64, Height: 12})
	view := ansi.Strip(updated.View().Content)

	if got, want := lineCount(view), 12; got != want {
		t.Fatalf("view line count = %d, want %d:\n%s", got, want, view)
	}
}

// The emotes quick-select strip was removed from the dashboard; Ctrl+E is the
// only surface for browsing emotes, so the main screen must stay clear of them.
func TestMainScreenHasNoPermanentEmotesSection(t *testing.T) {
	model := newMockModel("alpha", config.Default())
	model.width, model.height = 88, 22

	view := ansi.Strip(model.View().Content)
	if strings.Contains(view, "Emotes") || strings.Contains(view, "PogChamp") {
		t.Fatalf("dashboard still renders an emotes section:\n%s", view)
	}
}
