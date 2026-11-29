package app

import (
	"fmt"
	"io"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/twitch"
)

// Mock mode: the seeded chat source behind `twi chat --mock`, and the
// entry points that run the shell against it. Everything here exists to
// demonstrate and test the UI without credentials or network; the shell
// itself (model.go, update.go, shell_view.go) knows nothing about any of it.

// RunMock starts the deterministic non-network mock chat shell. When stdout is
// not an interactive terminal, it writes the initial Bubble Tea view and exits
// so tests and redirected commands do not block waiting for keyboard input.
func RunMock(w io.Writer, cfg config.Config) error {
	return RunMockWithOptions(w, cfg, ClientOptions{})
}

// RunMockWithOptions starts the deterministic non-network mock chat shell with
// optional app services and diagnostics. Non-interactive behavior matches
// RunMock.
func RunMockWithOptions(w io.Writer, cfg config.Config, opts ClientOptions) error {
	channel := "mock"
	if len(cfg.Chat.DefaultChannels) > 0 {
		channel = cfg.Chat.DefaultChannels[0]
	}

	model := newMockModelWithClock(channel, cfg, nil)
	model.debugLogger = opts.DebugLogger
	model.debugAppStart("mock", len(configuredChannels(channel, cfg.Chat.DefaultChannels)))
	if !isInteractiveTerminal(w) {
		_, err := fmt.Fprintln(w, ansi.Strip(model.View().Content))
		return err
	}
	source := newMockChatSource(incomingMockMessages(model.activeChannelName(), mockConnectedAt))
	defer source.Close()
	model.services.client = source
	model.services.systemNotifier = opts.SystemNotifier
	model.frames.splashUntil = splashDeadline(model.animationMode)
	model.terminalOutput = w

	options := []tea.ProgramOption{tea.WithOutput(w)}
	if opts.Context != nil {
		options = append(options, tea.WithContext(opts.Context))
	}
	program := tea.NewProgram(model, options...)
	_, err := program.Run()
	return err
}

// mockConnectedAt is when the mock session claims to have connected.
var mockConnectedAt = time.Date(2026, 7, 2, 20, 0, 0, 0, time.UTC)

func newMockModelWithClock(channel string, cfg config.Config, clock reveal.Clock) shellModel {
	connectedAt := mockConnectedAt
	model := newShellModel(channel, cfg, clock)
	channels := model.channels
	for _, channelName := range channels.channelNames() {
		state := channels.ensure(channelName)
		state.status = livechat.ConnectionState{
			Status:  livechat.ConnectionConnected,
			Channel: channelName,
			Detail:  "mock source ready: no network",
			At:      connectedAt,
		}
		state.messages = seededMockMessages(channelName, connectedAt)
		state.live = true
		state.liveStatusKnown = true
		state.liveSince = connectedAt
		state.viewerCount = 128
	}
	emoteEntries := make(map[string][]assets.EmoteEntry, len(channels.channelNames()))
	for _, channelName := range channels.channelNames() {
		emoteEntries[twitch.ChannelKey(channelName)] = sampleEmoteEntries()
	}
	model.sourceDetail = "mock source: no network"
	model.emotes.emoteEntries = emoteEntries
	return model
}

// sampleEmoteEntries seeds the Ctrl+E emote picker in --mock mode with
// well-known Twitch global emote names, so it is demoable without
// credentials or network access.
func sampleEmoteEntries() []assets.EmoteEntry {
	names := []string{
		"PogChamp", "LUL", "monkaS", "KEKW", "5Head", "EZ", "PagMan",
		"OMEGALUL", "Pog", "BibleThump", "TriHard", "VoHiYo", "ResidentSleeper",
		"NotLikeThis", "SeemsGood", "HeyGuys", "DansGame",
	}
	entries := make([]assets.EmoteEntry, 0, len(names)+11)
	entries = append(entries, assets.EmoteEntry{Name: "Kappa"})
	entries = append(entries, builtInEmojiEntries()...)
	for _, name := range names {
		entries = append(entries, assets.EmoteEntry{Name: name})
	}
	return entries
}

func seededMockMessages(channel string, startedAt time.Time) []twitch.ChatMessage {
	return []twitch.ChatMessage{
		{
			ID:          "mock-1",
			Channel:     channel,
			Timestamp:   startedAt.Add(time.Second),
			AuthorLogin: "twi_bot",
			DisplayName: "twi_bot",
			AuthorColor: "#9146ff",
			Text:        "✨ Mock chat is ready in the Bubble Tea shell. 💜",
			Type:        twitch.MessageTypeChat,
		},
		{
			ID:          "mock-2",
			Channel:     channel,
			Timestamp:   startedAt.Add(2 * time.Second),
			AuthorLogin: "viewer42",
			DisplayName: "viewer42",
			AuthorColor: "#00d1ff",
			Text:        "@twi_bot composer, help, and status regions are visible. 👀",
			Type:        twitch.MessageTypeChat,
		},
		{
			ID:          "mock-3",
			Channel:     channel,
			Timestamp:   startedAt.Add(3 * time.Second),
			AuthorLogin: "moderator",
			DisplayName: "moderator",
			AuthorColor: "#00f593",
			Text:        "🔔 No Twitch credentials or network calls are used for --mock.",
			Type:        twitch.MessageTypeNotice,
		},
	}
}

func incomingMockMessages(channel string, startedAt time.Time) []twitch.ChatMessage {
	return []twitch.ChatMessage{
		{
			ID:          "mock-live-1",
			Channel:     channel,
			Timestamp:   startedAt.Add(4 * time.Second),
			AuthorLogin: "new_viewer",
			DisplayName: "new_viewer",
			AuthorColor: "#ffb86c",
			Text:        "This incoming message reveals through animated chat frames. 🚀",
			Type:        twitch.MessageTypeChat,
		},
		{
			ID:          "mock-live-2",
			Channel:     channel,
			Timestamp:   startedAt.Add(5 * time.Second),
			AuthorLogin: "vip_guest",
			DisplayName: "vip_guest",
			AuthorColor: "#f38ba8",
			Text:        "Scrolling and the composer stay responsive while frames advance. 🎉",
			Type:        twitch.MessageTypeChat,
		},
	}
}

const mockIncomingDelay = 650 * time.Millisecond

// mockChatSource is the livechat.Source behind `twi chat --mock`. It sends its
// feed on Messages, mockIncomingDelay apart, then stays quiet until Close. It
// has no connection states (the mock model is seeded connected) and no Send.
type mockChatSource struct {
	messages  chan twitch.ChatMessage
	done      chan struct{}
	closeOnce sync.Once
	player    sync.WaitGroup
}

func newMockChatSource(feed []twitch.ChatMessage) *mockChatSource {
	source := &mockChatSource{messages: make(chan twitch.ChatMessage), done: make(chan struct{})}
	source.player.Go(func() { source.play(feed) })
	return source
}

func (s *mockChatSource) play(feed []twitch.ChatMessage) {
	for _, message := range feed {
		select {
		case <-time.After(mockIncomingDelay):
		case <-s.done:
			return
		}
		select {
		case s.messages <- message:
		case <-s.done:
			return
		}
	}
}

func (s *mockChatSource) Messages() <-chan twitch.ChatMessage { return s.messages }

func (s *mockChatSource) ConnectionStates() <-chan livechat.ConnectionState { return nil }

// Close stops the feed and closes Messages; calling it again does nothing.
func (s *mockChatSource) Close() error {
	s.closeOnce.Do(func() {
		close(s.done)
		s.player.Wait()
		close(s.messages)
	})
	return nil
}
