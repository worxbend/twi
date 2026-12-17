package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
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

func (s *recordingPreferencesStore) savedLayouts() []display.LayoutMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	layouts := make([]display.LayoutMode, 0, len(s.saved))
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
	if got := store.savedLayouts(); len(got) != 1 || got[0] != display.LayoutGrouped {
		t.Fatalf("saved layouts = %v, want [grouped]", got)
	}
	if got := h.notice(); got != "layout grouped" {
		t.Fatalf("notice = %q, want %q", got, "layout grouped")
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

	if got := store.savedLayouts(); len(got) != 1 || got[0] != display.LayoutCompact {
		t.Fatalf("saved layouts = %v, want only the newest [compact]", got)
	}
}

func TestStalePreferenceSaveFailureIsIgnored(t *testing.T) {
	store := &recordingPreferencesStore{fail: func(prefs config.UIPreferences) error {
		if prefs.MessageLayout == display.LayoutGrouped {
			return errors.New("disk full")
		}
		return nil
	}}
	h := newPreferencesHarness(t, store)

	first := h.send(ctrlG)
	second := h.send(ctrlG)
	h.run(first)
	h.run(second)

	if got := h.notice(); got != "layout compact" {
		t.Fatalf("notice = %q, want %q: a superseded save must not report", got, "layout compact")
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
	if h.m.overlays.active == overlayTheme {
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
	if got := h.notice(); !strings.Contains(got, "not saved: read-only file system") {
		t.Fatalf("notice = %q, want it to report the failed save", got)
	}
}

// quittingTerminal is an interactive terminal whose program plays keys into
// the shell and quits at once. Like Bubble Tea at quit, it drops the commands
// the keys returned, unless finishCommands runs them first.
type quittingTerminal struct {
	t              *testing.T
	keys           []tea.KeyPressMsg
	finishCommands bool
	saveWait       time.Duration
	stderr         bytes.Buffer
}

func (q *quittingTerminal) terminal() shellTerminal {
	return shellTerminal{
		interactive: func(io.Writer) bool { return true },
		run: func(model tea.Model, _ ...tea.ProgramOption) (tea.Model, error) {
			h := &shellHarness{t: q.t, m: model.(shellModel)}
			for _, key := range q.keys {
				if cmd := h.send(key); q.finishCommands {
					h.run(cmd)
				}
			}
			return h.m, nil
		},
		stderr:   &q.stderr,
		saveWait: q.saveWait,
	}
}

func TestQuitRightAfterAToggleStillSavesTheFinalPreferences(t *testing.T) {
	store := &recordingPreferencesStore{}
	h := newPreferencesHarness(t, store)
	quit := &quittingTerminal{t: t, keys: []tea.KeyPressMsg{ctrlG, ctrlG}, saveWait: time.Second}

	if err := runShell(&bytes.Buffer{}, h.m, ClientOptions{}, quit.terminal()); err != nil {
		t.Fatalf("runShell error = %v", err)
	}

	if got := store.savedLayouts(); len(got) != 1 || got[0] != display.LayoutCompact {
		t.Fatalf("saved layouts = %v, want the final [compact] exactly once", got)
	}
	if quit.stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want nothing after a good save", quit.stderr.String())
	}
}

func TestQuitDoesNotSaveAgainWhatTheShellAlreadySaved(t *testing.T) {
	store := &recordingPreferencesStore{}
	h := newPreferencesHarness(t, store)
	quit := &quittingTerminal{t: t, keys: []tea.KeyPressMsg{ctrlG}, finishCommands: true, saveWait: time.Second}

	if err := runShell(&bytes.Buffer{}, h.m, ClientOptions{}, quit.terminal()); err != nil {
		t.Fatalf("runShell error = %v", err)
	}

	if got := store.savedLayouts(); len(got) != 1 || got[0] != display.LayoutGrouped {
		t.Fatalf("saved layouts = %v, want [grouped] once", got)
	}
}

func TestQuitReportsAFailedFinalSaveOnStderr(t *testing.T) {
	store := &recordingPreferencesStore{fail: func(config.UIPreferences) error {
		return errors.New("read-only file system")
	}}
	h := newPreferencesHarness(t, store)
	quit := &quittingTerminal{t: t, keys: []tea.KeyPressMsg{ctrlG}, saveWait: time.Second}

	if err := runShell(&bytes.Buffer{}, h.m, ClientOptions{}, quit.terminal()); err != nil {
		t.Fatalf("runShell error = %v", err)
	}

	if got := quit.stderr.String(); !strings.Contains(got, "UI preferences may not be saved: read-only file system") {
		t.Fatalf("stderr = %q, want it to report the failed save", got)
	}
}

// hungPreferencesStore never finishes a save until the test ends.
type hungPreferencesStore struct{ release chan struct{} }

func (s hungPreferencesStore) Save(config.UIPreferences) error {
	<-s.release
	return nil
}

type panickingPreferencesStore struct{}

func (panickingPreferencesStore) Save(config.UIPreferences) error { panic("save boom") }

func TestPreferencesFlushSurvivesStorePanic(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	saving := widget.NewPreferenceSaving(panickingPreferencesStore{})
	_ = saving.Save("layout", config.Default().UI)
	err := saving.Flush(context.Background(), config.Default().UI)
	if err == nil || err.Error() != "internal error" {
		t.Fatalf("flush = %v, want internal error", err)
	}
	if !strings.Contains(logs.String(), "save boom") {
		t.Fatalf("panic log = %q, want the recovered value", logs.String())
	}
	if !strings.Contains(logs.String(), "stack=") {
		t.Fatalf("panic log = %q, want stack trace", logs.String())
	}
}

func TestQuitGivesUpOnAHungPreferencesSave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := hungPreferencesStore{release: make(chan struct{})}
		// runShell leaves the hung save running; release it so the bubble
		// ends with no goroutine left.
		t.Cleanup(func() { close(store.release) })
		h := newPreferencesHarness(t, store)
		const saveWait = 20 * time.Millisecond
		quit := &quittingTerminal{t: t, keys: []tea.KeyPressMsg{ctrlG}, saveWait: saveWait}

		returned := make(chan error, 1)
		go func() { returned <- runShell(&bytes.Buffer{}, h.m, ClientOptions{}, quit.terminal()) }()
		synctest.Sleep(saveWait)
		select {
		case err := <-returned:
			if err != nil {
				t.Fatalf("runShell error = %v", err)
			}
		default:
			t.Fatal("runShell still waiting on a hung save, want it to give up after saveWait")
		}

		if got := quit.stderr.String(); !strings.Contains(got, "UI preferences may not be saved") {
			t.Fatalf("stderr = %q, want it to report the abandoned save", got)
		}
	})
}

type gatedPreferencesStore struct {
	recordingPreferencesStore
	started chan struct{}
	release chan struct{}
}

func (s *gatedPreferencesStore) Save(prefs config.UIPreferences) error {
	close(s.started)
	<-s.release
	return s.recordingPreferencesStore.Save(prefs)
}

func TestSavePreferencesOnExitGrantsSaveWaitAfterCancelledContext(t *testing.T) {
	store := &gatedPreferencesStore{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(store.release)
		}
	}
	t.Cleanup(releaseOnce)

	h := newPreferencesHarness(t, store)
	_ = h.send(ctrlG)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stderr bytes.Buffer
	terminal := shellTerminal{stderr: &stderr, saveWait: time.Second}

	done := make(chan struct{})
	go func() {
		savePreferencesOnExit(ctx, h.m, terminal)
		close(done)
	}()

	select {
	case <-store.started:
		releaseOnce()
	case <-done:
		t.Fatalf("savePreferencesOnExit aborted on cancelled ctx before store saved: stderr=%q", stderr.String())
	}
	<-done

	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty on successful exit save", stderr.String())
	}
	if got := store.savedLayouts(); len(got) != 1 || got[0] != display.LayoutGrouped {
		t.Fatalf("saved layouts = %v, want [grouped]", got)
	}
}
