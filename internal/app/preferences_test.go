package app

import (
	"errors"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
)

// recordingPreferencesStore keeps every preferences snapshot it is asked to
// save. fail, when set, decides which saves return an error.
type recordingPreferencesStore struct {
	mu    sync.Mutex
	saved []config.UIPreferences
	fail  func(config.UIPreferences) error
}

func (s *recordingPreferencesStore) Save(prefs config.UIPreferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		if err := s.fail(prefs); err != nil {
			return err
		}
	}
	s.saved = append(s.saved, prefs)
	return nil
}

func (s *recordingPreferencesStore) savedLayouts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	layouts := make([]string, 0, len(s.saved))
	for _, prefs := range s.saved {
		layouts = append(layouts, prefs.MessageLayout)
	}
	return layouts
}

func newPreferencesHarness(t *testing.T, store PreferencesStore) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	return newLiveHarnessWithOptions(t, "alpha", cfg, nil, ClientOptions{Preferences: store})
}

// pressAndSave delivers key to model, runs the preferences save the key must
// return, and returns the model with the save's result applied.
func pressAndSave(t *testing.T, model shellModel, key tea.KeyPressMsg) shellModel {
	t.Helper()
	h := &shellHarness{t: t, m: model}
	save := h.send(key)
	if save == nil {
		t.Fatalf("%s returned no command, want the preferences save", key)
	}
	h.run(save)
	return h.m
}

var ctrlG = tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}

func TestDisplayToggleSavesFromACommandNotFromUpdate(t *testing.T) {
	store := &recordingPreferencesStore{}
	h := newPreferencesHarness(t, store)

	cmd := h.send(ctrlG)
	if got := store.savedLayouts(); len(got) != 0 {
		t.Fatalf("Update saved %v itself, want the save left to the returned command", got)
	}
	if cmd == nil {
		t.Fatal("ctrl+g returned no command, want the preferences save")
	}
	h.run(cmd)
	if got := store.savedLayouts(); len(got) != 1 || got[0] != string(display.LayoutGrouped) {
		t.Fatalf("saved layouts = %v, want [grouped]", got)
	}
	if got := h.feedback(); got != "layout grouped" {
		t.Fatalf("feedback = %q, want %q", got, "layout grouped")
	}
}

func TestOlderPreferenceSaveNeverOverwritesANewerOne(t *testing.T) {
	store := &recordingPreferencesStore{}
	h := newPreferencesHarness(t, store)

	first := h.send(ctrlG)
	second := h.send(ctrlG)
	// The runtime runs commands concurrently, so the older one may finish last.
	h.run(second)
	h.run(first)

	if got := store.savedLayouts(); len(got) != 1 || got[0] != string(display.LayoutCompact) {
		t.Fatalf("saved layouts = %v, want only the newest [compact]", got)
	}
}

func TestStalePreferenceSaveFailureIsIgnored(t *testing.T) {
	store := &recordingPreferencesStore{fail: func(prefs config.UIPreferences) error {
		if prefs.MessageLayout == string(display.LayoutGrouped) {
			return errors.New("disk full")
		}
		return nil
	}}
	h := newPreferencesHarness(t, store)

	first := h.send(ctrlG)
	second := h.send(ctrlG)
	h.run(first)
	h.run(second)

	if got := h.feedback(); got != "layout compact" {
		t.Fatalf("feedback = %q, want %q: a superseded save must not report", got, "layout compact")
	}
}

func TestThemePickerClosesOnEnterAndReportsAFailedSaveLater(t *testing.T) {
	store := &recordingPreferencesStore{fail: func(config.UIPreferences) error {
		return errors.New("read-only file system")
	}}
	h := newPreferencesHarness(t, store)
	h.resize(88, 18)
	h.press(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyDown})
	previewed := h.m.theme

	cmd := h.send(tea.KeyPressMsg{Code: tea.KeyEnter})
	if h.m.themeSettings.open {
		t.Fatal("theme picker still open after enter, want it closed before the save finishes")
	}
	if h.m.theme != previewed {
		t.Fatal("enter changed the previewed theme")
	}
	if cmd == nil {
		t.Fatal("enter returned no command, want the preferences save")
	}
	h.run(cmd)

	if h.m.theme != previewed {
		t.Fatal("a failed save reverted the chosen theme")
	}
	if got := h.feedback(); !strings.Contains(got, "not saved: read-only file system") {
		t.Fatalf("feedback = %q, want it to report the failed save", got)
	}
}
