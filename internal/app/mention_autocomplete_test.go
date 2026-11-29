package app

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

func TestComposerMentionPrefixOnlyMatchesWordLeadingAt(t *testing.T) {
	for _, test := range []struct {
		draft  string
		prefix string
		ok     bool
	}{
		{"@ali", "ali", true},
		{"hey @ali", "ali", true},
		{"@", "", true},
		{"hey", "", false},
		{"", "", false},
		// An "@" mid-word is an address or a handle already typed out, not a
		// completion request.
		{"mail@example", "", false},
		// A completed mention followed by more text is no longer being typed.
		{"@alice said", "", false},
	} {
		prefix, ok := composerMentionPrefix(test.draft)
		if ok != test.ok || prefix != test.prefix {
			t.Errorf("composerMentionPrefix(%q) = (%q, %v), want (%q, %v)", test.draft, prefix, ok, test.prefix, test.ok)
		}
	}
}

// mentionTestModel returns a composer-focused model whose roster holds three
// chatters sharing a "stream" prefix, most recently seen first.
func mentionTestModel(t *testing.T) shellModel {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	model := newMockModel("alpha", cfg)
	model.width, model.height = 90, 22
	model.focus = focusComposer

	now := time.Now()
	roster := model.activeChannelState().roster
	roster.observeMessage(twitch.ChatMessage{
		AuthorLogin: "streamerguy", DisplayName: "StreamerGuy", Timestamp: now,
		Badges: []twitch.Badge{{SetID: "broadcaster"}},
	})
	roster.observeMessage(twitch.ChatMessage{
		AuthorLogin: "streamfan99", DisplayName: "StreamFan99", Timestamp: now.Add(-time.Minute),
	})
	roster.observeMessage(twitch.ChatMessage{
		AuthorLogin: "unrelated", DisplayName: "Unrelated", Timestamp: now,
	})
	return model
}

func typeInComposer(model shellModel, text string) shellModel {
	for _, r := range text {
		updated, _ := model.Update(tea.KeyPressMsg{Text: string([]rune{r})})
		model = updated.(shellModel)
	}
	return model
}

func TestMentionAutocompleteSuggestsAndCompletesWithTab(t *testing.T) {
	model := typeInComposer(mentionTestModel(t), "hey @stream")

	matches := model.mentionSuggestions()
	if len(matches) != 2 {
		t.Fatalf("suggestions = %d, want 2 matching the 'stream' prefix", len(matches))
	}
	if matches[0].Login != "streamerguy" {
		t.Fatalf("first suggestion = %q, want the most recently seen chatter", matches[0].Login)
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "StreamerGuy") {
		t.Fatalf("composer view missing the suggestion strip:\n%s", view)
	}

	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	if got, want := model.activeChannelState().composer.text, "hey @StreamerGuy "; got != want {
		t.Fatalf("draft after tab = %q, want %q", got, want)
	}
	if got := model.mentionSuggestions(); len(got) != 0 {
		t.Fatalf("suggestions still open after accepting: %d", len(got))
	}
}

func TestMentionAutocompleteArrowsMoveSelection(t *testing.T) {
	model := typeInComposer(mentionTestModel(t), "@stream")

	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	if got, want := model.activeChannelState().composer.text, "@StreamFan99 "; got != want {
		t.Fatalf("draft after down+tab = %q, want %q", got, want)
	}

	// Selection wraps, so up from the first entry reaches the last.
	model = typeInComposer(mentionTestModel(t), "@stream")
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	model = updated.(shellModel)
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	if got, want := model.activeChannelState().composer.text, "@StreamFan99 "; got != want {
		t.Fatalf("draft after up+tab = %q, want %q (selection should wrap)", got, want)
	}
}

func TestMentionAutocompleteEscDismissesOnlyCurrentWord(t *testing.T) {
	model := typeInComposer(mentionTestModel(t), "@stream")

	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	if got := model.mentionSuggestions(); len(got) != 0 {
		t.Fatalf("suggestions = %d after esc, want 0", len(got))
	}

	// Typing more changes the prefix, so completion is offered again rather
	// than staying suppressed for the rest of the draft.
	model = typeInComposer(model, "e")
	if got := model.mentionSuggestions(); len(got) == 0 {
		t.Fatal("suggestions stayed dismissed after the prefix changed")
	}
}

func TestMentionAutocompleteLeavesKeysAloneWhenClosed(t *testing.T) {
	model := mentionTestModel(t)
	model.focus = focusChat

	// With no completion in flight, tab must still cycle focus.
	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	if model.focus != focusComposer {
		t.Fatalf("focus after tab = %v, want composer; tab was swallowed", model.focus)
	}

	// A draft with no @ offers nothing, so tab keeps cycling.
	model = typeInComposer(model, "plain text")
	updated, _ = model.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	model = updated.(shellModel)
	if model.focus != focusChat {
		t.Fatalf("focus after second tab = %v, want chat", model.focus)
	}
}

func TestMentionAutocompleteSkipsExactSingleMatch(t *testing.T) {
	model := typeInComposer(mentionTestModel(t), "@unrelated")
	if got := model.mentionSuggestions(); len(got) != 0 {
		t.Fatalf("suggestions = %d for an already-complete mention, want 0", len(got))
	}
}

func TestMentionAutocompleteEnterStillSends(t *testing.T) {
	model := typeInComposer(mentionTestModel(t), "@stream")
	if len(model.mentionSuggestions()) == 0 {
		t.Fatal("test setup failed: expected open suggestions")
	}

	// Enter must remain "send", not "accept completion" - losing the ability
	// to send while a strip happens to be open would be a serious regression.
	// This model has no chat client, so reaching the send path shows up as a
	// send failure rather than a cleared draft.
	updated, _ := model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	model = updated.(shellModel)
	state := model.activeChannelState()
	if state.sending.state != composerSendFailed {
		t.Fatalf("send state after enter = %v, want the send path to have run", state.sending.state)
	}
	if got := state.composer.text; got != "@stream" {
		t.Fatalf("draft after enter = %q, want it untouched by the suggestion strip", got)
	}
}

// mentionHarness returns a composer-focused harness whose roster holds one
// chatter, so a "@tan" draft has exactly that completion.
func mentionHarness(t *testing.T, login, displayName string) *shellHarness {
	t.Helper()
	h := newMockHarness(t, "alpha", config.Default(), nil)
	h.press(tea.KeyPressMsg{Code: tea.KeyTab})
	h.channel("alpha").roster.observeMessage(twitch.ChatMessage{
		AuthorLogin: login, DisplayName: displayName, Timestamp: time.Now(),
	})
	return h
}

func pressText(h *shellHarness, text string) {
	h.t.Helper()
	for _, r := range text {
		h.press(tea.KeyPressMsg{Text: string(r)})
	}
}

// FEAT-023: Twitch matches mentions against the login, so completion must
// not insert a localized display name.
func TestMentionAutocompleteInsertsTheLogin(t *testing.T) {
	tests := []struct {
		name        string
		login       string
		displayName string
		want        string
	}{
		{name: "localized display name", login: "tanaka", displayName: "田中", want: "hi @tanaka "},
		{name: "display name differs only in case", login: "tanakasan", displayName: "TanakaSan", want: "hi @TanakaSan "},
		{name: "no display name", login: "tanaka", displayName: "", want: "hi @tanaka "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := mentionHarness(t, tt.login, tt.displayName)
			pressText(h, "hi @tan")

			h.press(tea.KeyPressMsg{Code: tea.KeyTab})

			if got := h.composer(); got != tt.want {
				t.Fatalf("draft after tab = %q, want %q", got, tt.want)
			}
		})
	}
}

// FEAT-030: completing a mention near the 500-rune cap keeps the draft within
// it and says so.
func TestMentionAutocompleteRespectsTheDraftCap(t *testing.T) {
	h := mentionHarness(t, "tanaka", "")
	pressText(h, strings.Repeat("x", twitch.MaxChatMessageRunes-6)+" @tan")

	h.press(tea.KeyPressMsg{Code: tea.KeyTab})

	if got := utf8.RuneCountInString(h.composer()); got > twitch.MaxChatMessageRunes {
		t.Fatalf("draft after tab holds %d runes, want at most %d", got, twitch.MaxChatMessageRunes)
	}
	if got := h.channel("alpha").sending.feedback; got != draftCappedFeedback {
		t.Fatalf("feedback = %q, want %q", got, draftCappedFeedback)
	}
}

func TestMentionAutocompleteStripShowsLoginBesideLocalizedName(t *testing.T) {
	h := mentionHarness(t, "tanaka", "田中")
	h.resize(90, 22)

	pressText(h, "hi @tan")

	if view := h.view(); !strings.Contains(view, "[田中 (tanaka)]") {
		t.Fatalf("suggestion strip does not name the login that tab inserts:\n%s", view)
	}
}
