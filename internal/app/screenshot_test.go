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
	"github.com/worxbend/twi/internal/goldentest"
	"github.com/worxbend/twi/internal/twitch"
)

// regenerateScreenshotsCommand rewrites docs/assets/screenshots from what twi
// draws today.
const regenerateScreenshotsCommand = "TWI_WRITE_SCREENSHOTS=1 go test -count=1 ./internal/app -run TestWriteDocsScreenshots"

// screenshotDir holds the SVG screenshots the README and the microsite use.
var screenshotDir = filepath.Join("..", "..", "docs", "assets", "screenshots")

// TestWriteDocsScreenshots regenerates the SVG terminal screenshots used by
// the README and the microsite.
//
// It is a generator, not an assertion, so it is skipped unless
// TWI_WRITE_SCREENSHOTS=1, -update or TWI_UPDATE_GOLDENS=1 asks for it - CI
// must never write into the working tree. Run it with:
//
//	TWI_WRITE_SCREENSHOTS=1 go test -count=1 ./internal/app -run TestWriteDocsScreenshots
//
// Rendering the real View() rather than hand-drawing mockups keeps the
// screenshots true to what twi prints, and TestDocsScreenshotsAreCurrent
// fails when a committed one falls behind.
func TestWriteDocsScreenshots(t *testing.T) {
	if os.Getenv("TWI_WRITE_SCREENSHOTS") != "1" && !goldentest.Updating() {
		t.Skip("set TWI_WRITE_SCREENSHOTS=1 (or run with -update or TWI_UPDATE_GOLDENS=1) to regenerate docs screenshots")
	}

	if err := os.MkdirAll(screenshotDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", screenshotDir, err)
	}

	for _, shot := range screenshotScenes() {
		path := filepath.Join(screenshotDir, shot.name+".svg")
		if err := os.WriteFile(path, []byte(shot.svg(t)), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
		t.Logf("wrote %s", path)
	}
}

// TestDocsScreenshotsAreCurrent renders every screenshot scene the way
// TestWriteDocsScreenshots does and compares it with the committed SVG, so
// the docs cannot drift from what twi draws.
func TestDocsScreenshotsAreCurrent(t *testing.T) {
	for _, shot := range screenshotScenes() {
		t.Run(shot.name, func(t *testing.T) {
			path := filepath.Join(screenshotDir, shot.name+".svg")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile(%q) error = %v; regenerate with:\n\t%s", path, err, regenerateScreenshotsCommand)
			}
			if shot.svg(t) != string(want) {
				t.Fatalf("%s no longer matches what twi draws; regenerate with:\n\t%s", path, regenerateScreenshotsCommand)
			}
		})
	}
}

type screenshotScene struct {
	name   string
	title  string
	render func(t *testing.T) string
}

// svg renders the scene as the SVG screenshot the docs embed.
func (shot screenshotScene) svg(t *testing.T) string {
	t.Helper()
	return ansiToSVG(shot.render(t), shot.title)
}

func screenshotScenes() []screenshotScene {
	return []screenshotScene{
		{name: "chat-grouped", title: "twi — grouped layout", render: sceneGrouped},
		{name: "chat-inline", title: "twi — inline layout", render: sceneInline},
		{name: "mention-autocomplete", title: "twi — @mention autocomplete", render: sceneMentions},
		{name: "theme-picker", title: "twi — theme picker", render: sceneThemePicker},
	}
}

// newScreenshotHarness builds a deterministic, populated chat so every
// screenshot shows the same conversation under different settings.
func newScreenshotHarness(t *testing.T, theme string, layout string, width, height int) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	cfg.UI.ThemeName = theme
	cfg.UI.MessageLayout = display.LayoutMode(layout)
	cfg.Path = filepath.Join(t.TempDir(), "config.toml")
	cfg.Chat.DefaultChannels = []string{"pixelforge", "synthwave", "codegolf"}

	at := time.Date(2026, 8, 1, 20, 14, 0, 0, time.UTC)
	now := at.Add(8 * time.Minute)
	h := newMockHarness(t, "pixelforge", cfg, &appFakeClock{now: now})
	h.resize(width, height)
	h.m.frames.splashSkipped = true
	// Status metrics (the live timer and pulse) move only with frame ticks.
	// Chat ages use the injected clock until one lands; tick once at now.
	h.m.frames.lastFrameAt = now

	messages := screenshotMessages(at)
	harnessSeedSettled(h, messages)
	harnessDropReveals(h)
	state := h.channel("pixelforge")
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
		applyMembershipEvent(&h.m, twitch.MembershipEvent{
			Type: twitch.MembershipJoin, Channel: "pixelforge", Login: login, At: at,
		})
	}
	h.m.activity.Add(widget.ActivityEntry{Kind: widget.ActivityFollow, Channel: "pixelforge", Text: "chatfan22 followed", At: at.Add(5 * time.Minute), Actor: "chatfan22"})
	h.m.activity.Add(widget.ActivityEntry{Kind: widget.ActivityIRCEvent, Channel: "pixelforge", Text: "raid from synthwave", At: at.Add(6 * time.Minute), Actor: "synthwave"})
	h.m.activity.Add(widget.ActivityEntry{Kind: widget.ActivityCheer, Channel: "pixelforge", Text: "nova_dev cheered 500 bits", At: at.Add(7 * time.Minute), Actor: "nova_dev"})
	return h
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
	h := newScreenshotHarness(t, "claude", "grouped", 132, 30)
	return harnessDraw(h).Content
}

func sceneInline(t *testing.T) string {
	h := newScreenshotHarness(t, "tokyo-night", "inline", 132, 30)
	return harnessDraw(h).Content
}

func sceneMentions(t *testing.T) string {
	h := newScreenshotHarness(t, "catppuccin-mocha", "grouped", 132, 30)
	focusComposerByKey(h)
	h.setComposer("great point @nov")
	return harnessDraw(h).Content
}

func sceneThemePicker(t *testing.T) string {
	h := newScreenshotHarness(t, "claude", "grouped", 132, 30)
	toggleThemeSettings(&h.m)
	for range 9 {
		handleThemeSettingsKey(&h.m, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	return harnessDraw(h).Content
}
