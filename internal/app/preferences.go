package app

import (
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
// whole snapshot, so skipping the older one loses nothing.
type preferenceWriter struct {
	store  PreferencesStore
	mu     sync.Mutex
	newest uint64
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
	if seq < w.newest {
		// A newer snapshot was already written or tried; this result is
		// superseded and the shell ignores it.
		return nil
	}
	w.newest = seq
	return w.store.Save(prefs)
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
