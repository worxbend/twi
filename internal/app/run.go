package app

import (
	"context"
	"errors"
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/twitch"
	"golang.org/x/term"
)

type ClientOptions struct {
	SourceDetail         string
	Recorder             ChatRecorder
	Context              context.Context
	SystemNotifier       SystemNotifier
	StreamStatusResolver twitch.StreamLookup
	EmoteIndex           *assets.EmoteIndex
	DebugLogger          debuglog.Logger
	ChannelManager       twitch.ChannelManager
	GameLookup           twitch.GameLookup
	UserLookup           twitch.UserLookup
	MarkerManager        twitch.MarkerManager
	FollowerLookup       twitch.FollowerLookup
	SubscriptionLookup   twitch.SubscriptionLookup
	ClipManager          twitch.ClipManager
	FollowedChannels     twitch.FollowedChannelLookup
}

type fdWriter interface {
	Fd() uintptr
}

// RunClient starts the Bubble Tea chat shell against a real app-facing chat
// client. The client is closed when the shell exits.
func RunClient(w io.Writer, cfg config.Config, client ChatSource) error {
	return RunClientWithOptions(w, cfg, client, ClientOptions{})
}

// RunClientWithOptions starts the Bubble Tea chat shell with optional
// asynchronous app services such as avatar metadata resolution.
func RunClientWithOptions(w io.Writer, cfg config.Config, client ChatSource, opts ClientOptions) error {
	if client == nil {
		return errors.New("missing chat client")
	}
	defer client.Close()

	// No configured channel is a supported start: the shell opens on the
	// empty state and waits for the /channels picker.
	channel := ""
	if len(cfg.DefaultChannels) > 0 {
		channel = cfg.DefaultChannels[0]
	}

	interactive := isInteractiveTerminal(w)
	if interactive && opts.SystemNotifier == nil {
		opts.SystemNotifier = newDefaultSystemNotifier(w)
	}
	model := newLiveModelWithClockAndOptions(channel, cfg, client, nil, opts)
	model.debugAppStart("live", len(configuredChannels(channel, cfg.DefaultChannels)))
	if !interactive {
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

	options := append(programOptions(w, cfg), tea.WithContext(lifetime))
	program := tea.NewProgram(model, options...)
	_, err := program.Run()
	stop()
	return err
}

func programOptions(w io.Writer, cfg config.Config) []tea.ProgramOption {
	return []tea.ProgramOption{tea.WithOutput(w)}
}

func isInteractiveTerminal(w io.Writer) bool {
	file, ok := w.(fdWriter)
	return ok && term.IsTerminal(int(file.Fd()))
}
