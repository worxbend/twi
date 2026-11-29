package app

import (
	"context"
	"errors"
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/livechat"
	"golang.org/x/term"
)

type ClientOptions struct {
	SourceDetail   string
	Recorder       RecordingFailures
	Context        context.Context
	SystemNotifier SystemNotifier
	EmoteIndex     *assets.EmoteIndex
	DebugLogger    debuglog.Logger
	// Broadcast backs every Helix feature; nil (or a nil port inside it)
	// switches those features off.
	Broadcast *broadcast.Session
}

type fdWriter interface {
	Fd() uintptr
}

// RunClient starts the Bubble Tea chat shell against a real app-facing chat
// client. The client is closed when the shell exits.
func RunClient(w io.Writer, cfg config.Config, client livechat.Source) error {
	return RunClientWithOptions(w, cfg, client, ClientOptions{})
}

// RunClientWithOptions starts the Bubble Tea chat shell with optional
// asynchronous app services such as avatar metadata resolution.
func RunClientWithOptions(w io.Writer, cfg config.Config, client livechat.Source, opts ClientOptions) error {
	if client == nil {
		return errors.New("missing chat client")
	}
	defer client.Close()

	// No configured channel is a supported start: the shell opens on the
	// empty state and waits for the /channels picker.
	channel := ""
	if len(cfg.Chat.DefaultChannels) > 0 {
		channel = cfg.Chat.DefaultChannels[0]
	}

	model := newLiveModelWithClockAndOptions(channel, cfg, client, nil, opts)
	model.debugAppStart("live", len(configuredChannels(channel, cfg.Chat.DefaultChannels)))
	return runShell(w, model, opts)
}

// runShell runs a built shell. Without an interactive terminal it prints one
// frame and returns, so tests and redirected commands do not block waiting
// for keyboard input.
func runShell(w io.Writer, model shellModel, opts ClientOptions) error {
	if !isInteractiveTerminal(w) {
		_, err := fmt.Fprintln(w, ansi.Strip(model.View().Content))
		return err
	}
	model.frames.splashUntil = splashDeadline(model.animationMode)
	model.terminalOutput = w

	// Everything the shell asks Twitch for hangs off this context, so quitting
	// cancels the requests still in flight rather than leaving their goroutines
	// waiting on a socket nobody is going to read.
	base := opts.Context
	if base == nil {
		base = context.Background()
	}
	lifetime, stop := context.WithCancel(base)
	defer stop()
	model.lifetime = lifetime

	_, err := tea.NewProgram(model, tea.WithOutput(w), tea.WithContext(lifetime)).Run()
	return err
}

func isInteractiveTerminal(w io.Writer) bool {
	file, ok := w.(fdWriter)
	return ok && term.IsTerminal(int(file.Fd()))
}
