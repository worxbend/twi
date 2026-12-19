package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/livechat"
	"golang.org/x/term"
)

type ClientOptions struct {
	SourceDetail   string
	Recorder       RecordingFailures
	StartupNotice  string
	Context        context.Context
	SystemNotifier SystemNotifier
	EmoteIndex     *assets.EmoteIndex
	DebugLogger    DebugLogger
	// Broadcast backs every Helix feature; nil (or a nil port inside it)
	// switches those features off.
	Broadcast *broadcast.Session
	// Preferences saves the UI preferences the shell changes; nil keeps
	// them for this session only.
	Preferences PreferencesStore
	// Sender sends what the composer submits. Nil sends through the source
	// when it is a livechat.Sender; with neither, sending is unavailable.
	Sender livechat.Sender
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

// RunClientWithOptions starts the Bubble Tea chat shell against a real
// app-facing chat client, with the optional services in opts such as emote
// search and broadcast metadata. The client is closed when the shell exits.
func RunClientWithOptions(w io.Writer, shell config.ShellSettings, client livechat.Source, opts ClientOptions) error {
	if client == nil {
		return errors.New("missing chat client")
	}
	defer client.Close()

	// The shell opens the configured channels, the first one active. No
	// configured channel is a supported start: the shell opens on the empty
	// state and waits for the /channels picker.
	model := newLiveModelWithClockAndOptions("", shell, client, nil, opts)
	debugAppStart(model, "live")
	return runShell(w, model, opts, processTerminal())
}

// runShell runs a built shell on terminal. Without an interactive terminal it
// prints one frame and returns its write error, so redirected commands do not
// wait for keyboard input. An interactive run drops the frame write a terminal
// refused (EAGAIN, or EIO or EPIPE after a hangup), which Program.Run returns
// after a normal quit since Bubble Tea v2.1.3.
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
	lifetime, stop := context.WithCancel(cmp.Or(opts.Context, context.Background()))
	defer stop()
	model.lifetime = lifetime

	final, err := terminal.run(model, tea.WithOutput(w), tea.WithContext(lifetime))
	if shell, ok := final.(shellModel); ok {
		savePreferencesOnExit(lifetime, shell, terminal)
	}
	if pathErr, ok := errors.AsType[*os.PathError](err); ok && pathErr.Op == "write" &&
		(errors.Is(pathErr.Err, syscall.EAGAIN) || errors.Is(pathErr.Err, syscall.EIO) || errors.Is(pathErr.Err, syscall.EPIPE)) {
		return nil
	}
	return err
}

func isInteractiveTerminal(w io.Writer) bool {
	file, ok := w.(interface{ Fd() uintptr })
	return ok && term.IsTerminal(int(file.Fd()))
}
