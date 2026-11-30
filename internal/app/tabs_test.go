package app

import (
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/worxbend/twi/internal/config"
)

func TestTabBarShowsConfiguredUsernameAndActiveChat(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "viewer"
	cfg.Chat.DefaultChannels = []string{"alpha", "beta"}
	model := newMockModel("alpha", cfg)

	line := ansi.Strip(tabBarLine(model, 88))
	if !strings.Contains(line, "@viewer  #alpha") {
		t.Fatalf("tab bar missing username and active chat: %q", line)
	}

	model.channels.setActive("beta")
	line = ansi.Strip(tabBarLine(model, 88))
	if !strings.Contains(line, "@viewer  #beta") {
		t.Fatalf("tab bar did not follow active chat: %q", line)
	}
}

func TestTabBarShowsChatWithoutConfiguredUsername(t *testing.T) {
	model := newMockModel("example", config.Default())

	line := ansi.Strip(tabBarLine(model, 88))
	if !strings.Contains(line, "#example") {
		t.Fatalf("tab bar missing active chat: %q", line)
	}
	if strings.Contains(line, "@") {
		t.Fatalf("tab bar rendered an empty username: %q", line)
	}
}

func TestTabBarKeepsExactWidthAndUnicodeContextAtNarrowWidth(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "視聴者"
	model := newMockModel("配信", cfg)

	const width = 36
	line := ansi.Strip(tabBarLine(model, width))
	if got := lipgloss.Width(line); got != width {
		t.Fatalf("tab bar width = %d, want %d: %q", got, width, line)
	}
	if !strings.Contains(line, "*1:Chat") {
		if !strings.Contains(line, "*1") {
			t.Fatalf("narrow tab bar lost active tab control: %q", line)
		}
	}
	if !strings.Contains(line, "@視聴者  #配信") {
		t.Fatalf("narrow tab bar lost Unicode identity context: %q", line)
	}
}

func TestTabBarPrioritizesActiveChatAtVeryNarrowWidths(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "long_viewer_name"
	model := newMockModel("example", cfg)

	line := ansi.Strip(tabBarLine(model, 15))
	if !strings.Contains(line, "*1") || !strings.Contains(line, "#example") {
		t.Fatalf("very narrow tab bar missing active tab or chat: %q", line)
	}
	if strings.Contains(line, "long_viewer_name") {
		t.Fatalf("very narrow tab bar kept username ahead of active chat: %q", line)
	}
}

func TestTabBarContextSanitizesTerminalControlCharacters(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "view\x1b[31mer\nname"
	model := newMockModel("room\r\nname", cfg)

	username, channel := tabBarContextParts(model)
	if username != "@view[31mername" || channel != "#roomname" {
		t.Fatalf("tab bar context = %q %q, want controls dropped and the printable text kept", username, channel)
	}
}

func TestTabBarContextDropsRLOAndEscape(t *testing.T) {
	cfg := config.Default()
	cfg.Twitch.Username = "  a\x1b[2Jb  "
	model := newMockModel(" \u202eevil ", cfg)

	username, channel := tabBarContextParts(model)
	if username != "@a[2Jb" {
		t.Fatalf("username = %q, want @a[2Jb", username)
	}
	if channel != "#evil" {
		t.Fatalf("channel = %q, want #evil", channel)
	}
	line := tabBarLine(model, 88)
	if strings.Contains(line, "\x1b[2J") || strings.Contains(line, "\u202e") {
		t.Fatalf("tab bar line kept ESC or RLO: %q", line)
	}
}
