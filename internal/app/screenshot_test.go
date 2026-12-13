package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/twitch"
)

// TestWriteDocsScreenshots regenerates the SVG terminal screenshots used by
// the README and the microsite.
//
// It is a generator, not an assertion, so it is skipped unless
// TWI_WRITE_SCREENSHOTS=1 - CI must never write into the working tree. Run it
// with:
//
//	TWI_WRITE_SCREENSHOTS=1 go test ./internal/app -run TestWriteDocsScreenshots
//
// Rendering the real View() rather than hand-drawing mockups means the
// screenshots cannot drift away from what twi actually prints.
func TestWriteDocsScreenshots(t *testing.T) {
	if os.Getenv("TWI_WRITE_SCREENSHOTS") != "1" {
		t.Skip("set TWI_WRITE_SCREENSHOTS=1 to regenerate docs screenshots")
	}

	outDir := filepath.Join("..", "..", "docs", "assets", "screenshots")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", outDir, err)
	}

	for _, shot := range screenshotScenes() {
		svg := ansiToSVG(shot.render(t), shot.title)
		path := filepath.Join(outDir, shot.name+".svg")
		if err := os.WriteFile(path, []byte(svg), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
		t.Logf("wrote %s", path)
	}
}

type screenshotScene struct {
	name   string
	title  string
	render func(t *testing.T) string
}

func screenshotScenes() []screenshotScene {
	return []screenshotScene{
		{name: "chat-grouped", title: "twi — grouped layout", render: sceneGrouped},
		{name: "chat-inline", title: "twi — inline layout", render: sceneInline},
		{name: "mention-autocomplete", title: "twi — @mention autocomplete", render: sceneMentions},
		{name: "theme-picker", title: "twi — theme picker", render: sceneThemePicker},
	}
}

// screenshotModel builds a deterministic, populated chat so every screenshot
// shows the same conversation under different settings.
func screenshotModel(t *testing.T, theme string, layout string, width, height int) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.ThemeName = theme
	cfg.UI.MessageLayout = display.LayoutMode(layout)
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	cfg.Chat.DefaultChannels = []string{"pixelforge", "synthwave", "codegolf"}

	at := time.Date(2026, 8, 1, 20, 14, 0, 0, time.UTC)
	now := at.Add(8 * time.Minute)
	model := newMockModelWithClock("pixelforge", cfg, &appFakeClock{now: now})
	model.width, model.height = width, height
	model.frames.splashSkipped = true
	// View reads the last animation tick as "now"; left zero, author meta
	// falls back to the wall clock and "seen 3mo" drifts with the calendar.
	model.frames.lastFrameAt = now

	messages := screenshotMessages(at)
	state := activeChannelState(model)
	state.timeline.seedSettled(messages)
	state.timeline.dropReveals()
	state.stream.live = true
	state.stream.since = at.Add(-97 * time.Minute)
	state.stream.viewerCount = 1284
	for _, message := range messages {
		state.roster.ObserveMessage(message)
	}
	state.roster.ApplyFollowers([]broadcast.Follower{
		{UserLogin: "nova_dev", FollowedAt: at.Add(-420 * 24 * time.Hour)},
		{UserLogin: "syntaxerror", FollowedAt: at.Add(-63 * 24 * time.Hour)},
	})
	for _, login := range []string{"nova_dev", "syntaxerror", "lurkbot", "quietviewer", "chatfan22"} {
		applyMembershipEvent(&model, twitch.MembershipEvent{
			Type: twitch.MembershipJoin, Channel: "pixelforge", Login: login, At: at,
		})
	}
	model.activity.Add(widget.ActivityEntry{Kind: widget.ActivityFollow, Channel: "pixelforge", Text: "chatfan22 followed", At: at.Add(5 * time.Minute)})
	model.activity.Add(widget.ActivityEntry{Kind: widget.ActivityIRCEvent, Channel: "pixelforge", Text: "raid from synthwave", At: at.Add(6 * time.Minute)})
	model.activity.Add(widget.ActivityEntry{Kind: widget.ActivityCheer, Channel: "pixelforge", Text: "nova_dev cheered 500 bits", At: at.Add(7 * time.Minute)})
	return model
}

// screenshotMessages is the conversation every screenshot shows, one message
// a minute from at.
func screenshotMessages(at time.Time) []twitch.ChatMessage {
	return []twitch.ChatMessage{
		{
			ID: "m1", Channel: "pixelforge", AuthorLogin: "pixelforge", DisplayName: "PixelForge",
			Timestamp: at, Type: twitch.MessageTypeChat, Text: "welcome in, we're building the render pipeline today 🔥",
			Badges: []twitch.Badge{{SetID: "broadcaster", ID: "1"}},
		},
		{
			ID: "m2", Channel: "pixelforge", AuthorLogin: "nova_dev", DisplayName: "nova_dev",
			Timestamp: at.Add(time.Minute), Type: twitch.MessageTypeChat, Text: "finally a chat client that lives in my terminal Kappa",
			Badges: []twitch.Badge{{SetID: "moderator", ID: "1"}, {SetID: "subscriber", ID: "12", Info: "26"}},
		},
		{
			ID: "m3", Channel: "pixelforge", AuthorLogin: "nova_dev", DisplayName: "nova_dev",
			Timestamp: at.Add(2 * time.Minute), Type: twitch.MessageTypeChat, Text: "grouped layout is really nice for reading back",
		},
		{
			ID: "m4", Channel: "pixelforge", AuthorLogin: "syntaxerror", DisplayName: "SyntaxError",
			Timestamp: at.Add(3 * time.Minute), Type: twitch.MessageTypeChat, Text: "@nova_dev agreed 💜 the swatches sold me",
			Badges: []twitch.Badge{{SetID: "vip", ID: "1"}},
		},
		{
			ID: "m5", Channel: "pixelforge", AuthorLogin: "lurkbot", DisplayName: "lurkbot",
			Timestamp: at.Add(4 * time.Minute), Type: twitch.MessageTypeChat, Text: "no browser tab, no problem ✨",
		},
	}
}

func sceneGrouped(t *testing.T) string {
	model := screenshotModel(t, "claude", "grouped", 132, 30)
	return model.View().Content
}

func sceneInline(t *testing.T) string {
	model := screenshotModel(t, "tokyo-night", "inline", 132, 30)
	return model.View().Content
}

func sceneMentions(t *testing.T) string {
	model := screenshotModel(t, "catppuccin-mocha", "grouped", 132, 30)
	model.focus = focusComposer
	activeChannelState(model).composer.text = "great point @nov"
	return model.View().Content
}

func sceneThemePicker(t *testing.T) string {
	model := screenshotModel(t, "claude", "grouped", 132, 30)
	toggleThemeSettings(&model)
	for i := 0; i < 9; i++ {
		handleThemeSettingsKey(&model, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	return model.View().Content
}
