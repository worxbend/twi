package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/twitch"
)

// TestInspectPaneStripsTerminalEscapes is a regression test for a control
// sequence reaching the terminal through the inspect panel.
//
// The panel exists to show a message exactly as Twitch delivered it -- raw IRC
// tags included -- which makes it the one view that deliberately renders
// attacker-controlled text that has bypassed the normal rendering path. It was
// passed only through redactSensitive, which looks for credentials and has
// nothing to say about control characters, so a tag value could clear the
// screen, reposition the cursor, or set a scroll region.
//
// Every one of these is real IRC tag content: Twitch forwards unknown tags
// verbatim, so the value is whatever the sender put there.
func TestInspectPaneStripsTerminalEscapes(t *testing.T) {
	const (
		clearScreen  = "\x1b[2J"
		moveCursor   = "\x1b[10;10H"
		bell         = "\x07"
		scrollRegion = "\x1b[1;5r"
	)
	message := twitch.ChatMessage{
		ID:          "abc",
		Channel:     "example",
		AuthorLogin: "chatter",
		Text:        "hello",
		RawTags: map[string]string{
			"custom-tag" + bell:     clearScreen + "value",
			"another":               moveCursor + scrollRegion,
			"reply-parent-msg-body": "quoted" + clearScreen,
		},
	}

	line := inspectFieldValue(t, widget.InspectFields(message, message.RawTags, inspectAllFields), "raw tags")
	for name, seq := range map[string]string{
		"clear screen":  clearScreen,
		"cursor move":   moveCursor,
		"bell":          bell,
		"scroll region": scrollRegion,
	} {
		if strings.Contains(line, seq) {
			t.Errorf("inspect raw-tags line leaked a %s escape: %q", name, line)
		}
	}
	if strings.Contains(line, "\x1b") {
		t.Errorf("inspect raw-tags line still contains ESC: %q", line)
	}
}

// TestInspectPaneStripsEscapesFromEveryDiagnosticField covers the other fields
// the panel renders from the wire, not just raw tags.
func TestInspectPaneStripsEscapesFromEveryDiagnosticField(t *testing.T) {
	const esc = "\x1b[2J"
	message := twitch.ChatMessage{
		ID:          "id" + esc,
		Channel:     "chan" + esc,
		AuthorLogin: "login" + esc,
		DisplayName: "display" + esc,
		AuthorColor: "#fff" + esc,
		Badges:      []twitch.Badge{{SetID: "mod" + esc, ID: "1" + esc, Info: "info" + esc}},
		Reply:       &twitch.Reply{ParentMessageID: "pid" + esc, ParentLogin: "plogin" + esc, ParentText: "ptext" + esc},
		Emotes:      []twitch.Emote{{ID: "e" + esc, Name: "Kappa" + esc}},
	}

	fields := widget.InspectFields(message, nil, inspectAllFields)
	for _, name := range []string{"message", "author", "badges", "reply", "emotes"} {
		inspectFieldValue(t, fields, name)
	}
	for _, field := range fields {
		if strings.Contains(field.Key+field.Value, "\x1b") {
			t.Errorf("inspect %s field leaked an escape: %q", field.Key, field.Value)
		}
	}
}

// inspectAllFields is a row limit no inspected message reaches.
const inspectAllFields = 99

// inspectFieldValue is the value of the field named key, failing the test
// when fields has none.
func inspectFieldValue(t *testing.T, fields []widget.Field, key string) string {
	t.Helper()
	for _, field := range fields {
		if field.Key == key {
			return field.Value
		}
	}
	t.Fatalf("inspect fields %q have no %q field", fields, key)
	return ""
}

func inspectFixtureMessage() (twitch.ChatMessage, string, []string) {
	secretToken := "oauth" + ":" + "secret-token"
	clientSecretKey := strings.Join([]string{"client", "secret"}, "_")
	clientSecretValue := "client" + "SecretValue"
	bearerSecret := "bearer" + "SecretValue"
	querySecret := "query" + "SecretValue"
	message := twitch.ChatMessage{
		ID:          "inspect-1",
		Channel:     "example",
		Timestamp:   time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC),
		AuthorLogin: "viewer_login",
		AuthorID:    "user-123",
		DisplayName: "Viewer",
		AuthorColor: "#00d1ff",
		Badges: []twitch.Badge{
			{SetID: "moderator", ID: "1", Info: "primary", Ref: twitch.AssetRef{Kind: "badge", ID: "moderator/1", URL: "https://cdn.example.invalid/badge.png"}},
		},
		Text: "please do not show " + secretToken,
		Fragments: []twitch.MessageFragment{
			{Type: twitch.FragmentText, Text: "hello"},
			{Type: twitch.FragmentEmote, Text: "Kappa", Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25", URL: "https://cdn.example.invalid/emote.png"}},
		},
		Emotes: []twitch.Emote{{ID: "25", Name: "Kappa", Start: 0, End: 4, Ref: twitch.AssetRef{Kind: "twitch_emote", ID: "25"}}},
		Type:   twitch.MessageTypeChat,
		RawTags: map[string]string{
			"id":             "inspect-1",
			clientSecretKey:  clientSecretValue,
			"notice":         "Bearer " + bearerSecret,
			"redirect-query": "https://example.invalid/callback?access_token=" + querySecret,
		},
	}
	return message, clientSecretKey, []string{secretToken, clientSecretValue, bearerSecret, querySecret}
}

func TestInspectPanelShowsSelectedMessageMetadataAndRedactsDiagnostics(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	message, clientSecretKey, secrets := inspectFixtureMessage()
	harnessSeedSettled(h, []twitch.ChatMessage{message})
	h.setReply(replyContextFromMessage(message))

	if cmd := h.press(tea.KeyPressMsg{Text: "K"}); cmd != nil {
		t.Fatalf("inspect toggle returned command %#v, want nil", cmd)
	}
	if !h.overlayOpen(overlayInspect) {
		t.Fatal("inspect closed, want open")
	}

	view := h.view()
	for _, want := range []string{
		"id=inspect-1",
		" author ",
		"display=Viewer",
		" badges ",
		"moderator/1(primary) ref=badge:moderator/1",
		" raw tags ",
		clientSecretKey + "=[redacted]",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("inspect view missing %q:\n%s", want, view)
		}
	}
	// The pane's title already says Inspect; no row inside repeats it.
	if strings.Contains(view, "Inspect:") {
		t.Fatalf("inspect view repeats its title inside the pane:\n%s", view)
	}
	for _, secret := range secrets {
		if strings.Contains(view, secret) {
			t.Fatalf("inspect view leaked %q:\n%s", secret, view)
		}
	}
	if strings.Contains(view, "https://cdn.example.invalid") {
		t.Fatalf("inspect view exposed asset URL:\n%s", view)
	}
	if !strings.Contains(view, "[redacted]") {
		t.Fatalf("inspect view missing redaction marker:\n%s", view)
	}
}

func TestInspectPanelOpenClosePreservesComposerSelectionReplyAndScroll(t *testing.T) {
	h := newMockHarness(t, "example", config.Default(), nil)
	harnessSeedSettled(h, numberedMockMessages("example", 18))
	h.resize(88, 18)
	h.setComposer("draft text")
	h.setReply(replyContextFromMessage(h.messages()[12]))
	harnessSetScroll(h, 3)

	beforeReply := *h.reply()
	if cmd := h.press(tea.KeyPressMsg{Text: "K"}); cmd != nil {
		t.Fatalf("open inspect returned command %#v, want nil", cmd)
	}
	if !h.overlayOpen(overlayInspect) {
		t.Fatal("inspect closed after open, want open")
	}
	assertInspectStatePreserved(t, h, "open", beforeReply)

	if cmd := h.press(tea.KeyPressMsg{Code: tea.KeyEsc}); cmd != nil {
		t.Fatalf("close inspect returned command %#v, want nil", cmd)
	}
	if h.overlayOpen(overlayInspect) {
		t.Fatal("inspect open after esc, want closed")
	}
	assertInspectStatePreserved(t, h, "close", beforeReply)
	if got, want := h.focus(), focusChat; got != want {
		t.Fatalf("focus after close = %v, want %v", got, want)
	}
}

func assertInspectStatePreserved(t *testing.T, h *shellHarness, phase string, beforeReply composerReplyContext) {
	t.Helper()
	if got, want := h.composer(), "draft text"; got != want {
		t.Fatalf("composerText after %s = %q, want %q", phase, got, want)
	}
	if got, want := h.scroll(), 3; got != want {
		t.Fatalf("scrollOffset after %s = %d, want %d", phase, got, want)
	}
	if h.reply() == nil || *h.reply() != beforeReply {
		t.Fatalf("replyTo after %s = %#v, want %#v", phase, h.reply(), beforeReply)
	}
}
