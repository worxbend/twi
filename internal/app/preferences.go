package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
)

// PreferencesStore saves the UI preferences the shell changes at runtime: the
// display toggles and the theme picker. The command layer passes the config
// file's store; a nil store keeps those changes for this session only.
type PreferencesStore interface {
	Save(prefs config.UIPreferences) error
}

// preferencesSavedMsg reports one finished save. seq numbers the save, so
// the shell reports only the outcome of the newest one.
type preferencesSavedMsg struct {
	seq   uint64
	label string
	err   error
}

// preferenceSaving numbers the shell's saves. Saves run as commands, off the
// UI loop: a slow or hung filesystem must not freeze input and rendering.
type preferenceSaving struct {
	// seq is the newest save the shell asked for.
	seq uint64
	// writer is shared by every copy of the model; nil means no store.
	writer *preferenceWriter
}

// preferenceWriter runs saves one at a time and never writes a snapshot older
// than one it already tried. Bubble Tea runs commands concurrently, so two
// quick toggles may reach the store in either order; each save carries the
// whole snapshot, so skipping the older one loses nothing. It also tries each
// snapshot at most once, so the save on exit never repeats a command's save.
type preferenceWriter struct {
	store  PreferencesStore
	mu     sync.Mutex
	newest uint64
	// newestErr is the outcome of the save numbered newest.
	newestErr error
}

func newPreferenceSaving(store PreferencesStore) preferenceSaving {
	if store == nil {
		return preferenceSaving{}
	}
	return preferenceSaving{writer: &preferenceWriter{store: store}}
}

// save returns the command that saves prefs and reports the outcome under
// label. Without a store it returns nil: there is nothing to report.
func (s *preferenceSaving) save(label string, prefs config.UIPreferences) tea.Cmd {
	if s.writer == nil {
		return nil
	}
	s.seq++
	seq, writer := s.seq, s.writer
	return func() tea.Msg {
		return preferencesSavedMsg{seq: seq, label: label, err: writer.write(seq, prefs)}
	}
}

func (w *preferenceWriter) write(seq uint64, prefs config.UIPreferences) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case seq < w.newest:
		// A newer snapshot was already written or tried; this result is
		// superseded and the shell ignores it.
		return nil
	case seq == w.newest:
		// This snapshot was already tried; its outcome stands.
		return w.newestErr
	}
	w.newest = seq
	w.newestErr = w.store.Save(prefs)
	return w.newestErr
}

// flush saves prefs, the shell's newest snapshot, unless that save was
// already tried, and waits for it until ctx ends. Bubble Tea drops the
// commands still pending when it quits, so the newest save may never have
// run. A save still stuck on a hung file system is left running: the
// process is exiting.
func (s preferenceSaving) flush(ctx context.Context, prefs config.UIPreferences) error {
	if s.writer == nil || s.seq == 0 {
		return nil
	}
	done := make(chan error, 1)
	go func() {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			slog.Default().Error("preferences save panicked", slog.String("panic", fmt.Sprint(recovered)))
			done <- errors.New("internal error")
		}()
		done <- s.writer.write(s.seq, prefs)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("gave up waiting for the config file: %w", ctx.Err())
	}
}

// savePreferencesOnExit flushes the final shell's preferences within
// terminal.saveWait. The shell has no status bar any more, so a failure goes
// to terminal.stderr and the debug log.
func savePreferencesOnExit(ctx context.Context, final shellModel, terminal shellTerminal) {
	wait, cancel := context.WithTimeout(ctx, terminal.saveWait)
	defer cancel()
	err := final.settings.saving.flush(wait, final.settings.prefs)
	if err == nil {
		return
	}
	reason := config.RedactDisplayValue(err.Error())
	final.debugLogger.Log(ctx, debugEventPreferencesExitSaveFailed, slog.String(debugKeyError, reason))
	fmt.Fprintf(terminal.stderr, "twi: UI preferences may not be saved: %s\n", reason)
}

// failureFeedback is the status text for msg: set only when msg is the
// newest save and it failed. A success needs no text, because the change
// was reported when it was made.
func (s preferenceSaving) failureFeedback(msg preferencesSavedMsg) (string, bool) {
	if msg.seq != s.seq || msg.err == nil {
		return "", false
	}
	return msg.label + " (not saved: " + config.RedactDisplayValue(msg.err.Error()) + ")", true
}
