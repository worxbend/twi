package widget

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
type PreferencesSavedMsg struct {
	Seq   uint64
	Label string
	Err   error
}

// preferenceSaving numbers the shell's saves. Saves run as commands, off the
// UI loop: a slow or hung filesystem must not freeze input and rendering.
type PreferenceSaving struct {
	// seq is the newest save the shell asked for.
	Seq uint64
	// writer is shared by every copy of the model; nil means no store.
	Writer *PreferenceWriter
}

// preferenceWriter runs saves one at a time and never writes a snapshot older
// than one it already tried. Bubble Tea runs commands concurrently, so two
// quick toggles may reach the store in either order; each save carries the
// whole snapshot, so skipping the older one loses nothing. It also tries each
// snapshot at most once, so the save on exit never repeats a command's save.
type PreferenceWriter struct {
	Store  PreferencesStore
	Mu     sync.Mutex
	Newest uint64
	// newestErr is the outcome of the save numbered newest.
	NewestErr error
}

func NewPreferenceSaving(store PreferencesStore) PreferenceSaving {
	if store == nil {
		return PreferenceSaving{}
	}
	return PreferenceSaving{Writer: &PreferenceWriter{Store: store}}
}

// save returns the command that saves prefs and reports the outcome under
// label. Without a store it returns nil: there is nothing to report.
func (s *PreferenceSaving) Save(label string, prefs config.UIPreferences) tea.Cmd {
	if s.Writer == nil {
		return nil
	}
	s.Seq++
	seq, writer := s.Seq, s.Writer
	return func() tea.Msg {
		return PreferencesSavedMsg{Seq: seq, Label: label, Err: writer.Write(seq, prefs)}
	}
}

func (w *PreferenceWriter) Write(seq uint64, prefs config.UIPreferences) error {
	w.Mu.Lock()
	defer w.Mu.Unlock()
	switch {
	case seq < w.Newest:
		// A newer snapshot was already written or tried; this result is
		// superseded and the shell ignores it.
		return nil
	case seq == w.Newest:
		// This snapshot was already tried; its outcome stands.
		return w.NewestErr
	}
	w.Newest = seq
	w.NewestErr = w.Store.Save(prefs)
	return w.NewestErr
}

// flush saves prefs, the shell's newest snapshot, unless that save was
// already tried, and waits for it until ctx ends. Bubble Tea drops the
// commands still pending when it quits, so the newest save may never have
// run. A save still stuck on a hung file system is left running: the
// process is exiting.
func (s PreferenceSaving) Flush(ctx context.Context, prefs config.UIPreferences) error {
	if s.Writer == nil || s.Seq == 0 {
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
		done <- s.Writer.Write(s.Seq, prefs)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("gave up waiting for the config file: %w", ctx.Err())
	}
}

// failureFeedback is the status text for msg: set only when msg is the
// newest save and it failed. A success needs no text, because the change
// was reported when it was made.
func (s PreferenceSaving) FailureFeedback(msg PreferencesSavedMsg) (string, bool) {
	if msg.Seq != s.Seq || msg.Err == nil {
		return "", false
	}
	return msg.Label + " (not saved: " + config.RedactDisplayValue(msg.Err.Error()) + ")", true
}
