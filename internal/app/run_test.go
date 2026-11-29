package app

import (
	"bytes"
	"context"
	"io"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
)

// recordingTerminal is an interactive terminal whose run returns at once,
// keeping the model and options the shell would have started with.
type recordingTerminal struct {
	runs    int
	model   shellModel
	options []tea.ProgramOption
}

func (r *recordingTerminal) terminal() shellTerminal {
	return shellTerminal{
		interactive: func(io.Writer) bool { return true },
		run: func(model tea.Model, options ...tea.ProgramOption) (tea.Model, error) {
			r.runs++
			r.model, _ = model.(shellModel)
			r.options = options
			return model, nil
		},
	}
}

type lifetimeKey struct{}

// assertLifetimeEnded checks that the shell ran once with a lifetime derived
// from parent that was cancelled by the time the run returned.
func (r *recordingTerminal) assertLifetimeEnded(t *testing.T, parent context.Context) {
	t.Helper()
	if r.runs != 1 {
		t.Fatalf("terminal ran %d times, want 1", r.runs)
	}
	lifetime := r.model.lifetime
	if lifetime == nil {
		t.Fatal("shell ran without a lifetime context")
	}
	if lifetime.Value(lifetimeKey{}) != parent.Value(lifetimeKey{}) {
		t.Fatal("shell lifetime does not derive from ClientOptions.Context")
	}
	if lifetime.Err() == nil {
		t.Fatal("shell lifetime still live after the program returned")
	}
}

func TestRunShellRunsInteractiveShellOnItsLifetime(t *testing.T) {
	parent := context.WithValue(context.Background(), lifetimeKey{}, "parent")
	var out bytes.Buffer
	recorder := &recordingTerminal{}
	model := newMockModel("example", config.Default())

	if err := runShell(&out, model, ClientOptions{Context: parent}, recorder.terminal()); err != nil {
		t.Fatalf("runShell error = %v", err)
	}

	recorder.assertLifetimeEnded(t, parent)
	if got, want := len(recorder.options), 2; got != want {
		t.Fatalf("program options = %d, want %d (output and lifetime)", got, want)
	}
	if recorder.model.terminalOutput != &out {
		t.Fatal("shell terminal output is not the writer it was run on")
	}
	if out.Len() != 0 {
		t.Fatalf("interactive run printed a static frame:\n%s", out.String())
	}
}

// Mock mode runs on the same lifetime as live mode (PLAN A7): what the shell
// starts, such as a desktop notification, is cancelled when it exits, and
// the mock source is closed.
func TestRunMockRunsTheShellOnItsLifetime(t *testing.T) {
	parent := context.WithValue(context.Background(), lifetimeKey{}, "parent")
	recorder := &recordingTerminal{}

	if err := runMock(&bytes.Buffer{}, config.Default(), ClientOptions{Context: parent}, recorder.terminal()); err != nil {
		t.Fatalf("runMock error = %v", err)
	}

	recorder.assertLifetimeEnded(t, parent)
	source, ok := recorder.model.services.client.(*mockChatSource)
	if !ok {
		t.Fatalf("mock shell client = %T, want *mockChatSource", recorder.model.services.client)
	}
	if _, open := <-source.Messages(); open {
		t.Fatal("mock source still open after the shell exited")
	}
}

func TestRunShellPrintsOneFrameWithoutATerminal(t *testing.T) {
	var out bytes.Buffer
	terminal := shellTerminal{
		interactive: func(io.Writer) bool { return false },
		run: func(model tea.Model, _ ...tea.ProgramOption) (tea.Model, error) {
			t.Fatal("non-interactive output started a program")
			return model, nil
		},
	}

	if err := runShell(&out, newMockModel("example", config.Default()), ClientOptions{}, terminal); err != nil {
		t.Fatalf("runShell error = %v", err)
	}

	if !bytes.Contains(out.Bytes(), []byte("#example")) {
		t.Fatalf("frame does not name the channel:\n%s", out.String())
	}
}
