package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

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
	// Preferences saves the UI preferences the shell changes; nil keeps
	// them for this session only.
	Preferences PreferencesStore
}

type fdWriter interface {
	Fd() uintptr
}

// shellTerminal is what a built shell runs on: interactive reports whether w
// is a terminal the shell can take over, and run drives the Bubble Tea
// program until it quits and returns the final model. stderr takes what the
// shell reports after it hands the terminal back, and saveWait bounds how
// long exit waits for the last preferences save. Tests pass their own to run
// a shell without a TTY.
type shellTerminal struct {
	interactive func(w io.Writer) bool
	run         func(model tea.Model, options ...tea.ProgramOption) (tea.Model, error)
	stderr      io.Writer
	saveWait    time.Duration
}

// exitSaveWait is how long exit waits for the last preferences save before
// giving up on a hung file system.
const exitSaveWait = 2 * time.Second

func processTerminal() shellTerminal {
	return shellTerminal{interactive: isInteractiveTerminal, run: runProgram, stderr: os.Stderr, saveWait: exitSaveWait}
}

func runProgram(model tea.Model, options ...tea.ProgramOption) (tea.Model, error) {
	return tea.NewProgram(model, options...).Run()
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
	debugAppStart(model, "live", len(configuredChannels(channel, cfg.Chat.DefaultChannels)))
	return runShell(w, model, opts, processTerminal())
}

// runShell runs a built shell on terminal. Without an interactive terminal it
// prints one frame and returns, so tests and redirected commands do not block
// waiting for keyboard input.
func runShell(w io.Writer, model shellModel, opts ClientOptions, terminal shellTerminal) error {
	if !terminal.interactive(w) {
		_, err := fmt.Fprintln(w, ansi.Strip(model.View().Content))
		return err
	}
	model.frames.splashUntil = splashDeadline(model.motion.mode())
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

	final, err := terminal.run(model, tea.WithOutput(w), tea.WithContext(lifetime))
	if shell, ok := final.(shellModel); ok {
		savePreferencesOnExit(lifetime, shell, terminal)
	}
	return err
}

func isInteractiveTerminal(w io.Writer) bool {
	file, ok := w.(fdWriter)
	return ok && term.IsTerminal(int(file.Fd()))
}
