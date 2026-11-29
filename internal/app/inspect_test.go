package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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

	line := inspectRawTagsLine(message.RawTags)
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

	for name, line := range map[string]string{
		"message": inspectMessageLine(message),
		"author":  inspectAuthorLine(message),
		"badges":  inspectBadgesLine(message.Badges),
		"reply":   inspectReplyLine(message.Reply),
		"emotes":  inspectEmotesLine(message.Emotes),
	} {
		if strings.Contains(line, "\x1b") {
			t.Errorf("inspect %s line leaked an escape: %q", name, line)
		}
	}
}

func TestInspectPanelShowsSelectedMessageMetadataAndRedactsDiagnostics(t *testing.T) {
	model := newMockModel("example", config.Default())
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
	model.activeChannelState().timeline.seedSettled([]twitch.ChatMessage{message})
	model.activeChannelState().composer.replyTo = replyContextFromMessage(message)

	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{'K'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("inspect toggle returned command %#v, want nil", cmd)
	}
	if model.overlays.active != overlayInspect {
		t.Fatal("inspect closed, want open")
	}

	view := ansi.Strip(model.View().Content)
	for _, want := range []string{
		"Inspect: selected message",
		"id=inspect-1",
		"author:",
		"display=Viewer",
		"badges: moderator/1(primary) ref=badge:moderator/1",
		"raw tags:",
		clientSecretKey + "=[redacted]",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("inspect view missing %q:\n%s", want, view)
		}
	}
	for _, secret := range []string{secretToken, clientSecretValue, bearerSecret, querySecret} {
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
	model := newMockModel("example", config.Default())
	model.activeChannelState().timeline.seedSettled(numberedMockMessages("example", 18))
	model.width = 88
	model.height = 18
	state := model.activeChannelState()
	state.composer.text = "draft text"
	state.composer.replyTo = replyContextFromMessage(state.timeline.messages[12])
	state.timeline.scrollOffset = 3
	model.focus = focusChat

	beforeReply := *state.composer.replyTo
	updated, cmd := model.Update(tea.KeyPressMsg{Text: string([]rune{'K'})})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("open inspect returned command %#v, want nil", cmd)
	}
	if model.overlays.active != overlayInspect {
		t.Fatal("inspect closed after open, want open")
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composerText after open = %q, want %q", got, want)
	}
	if got, want := model.activeChannelState().timeline.scrollOffset, 3; got != want {
		t.Fatalf("scrollOffset after open = %d, want %d", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("replyTo after open = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}

	updated, cmd = model.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	model = updated.(shellModel)
	if cmd != nil {
		t.Fatalf("close inspect returned command %#v, want nil", cmd)
	}
	if model.overlays.active == overlayInspect {
		t.Fatal("inspect open after esc, want closed")
	}
	if got, want := model.activeChannelState().composer.text, "draft text"; got != want {
		t.Fatalf("composerText after close = %q, want %q", got, want)
	}
	if got, want := model.activeChannelState().timeline.scrollOffset, 3; got != want {
		t.Fatalf("scrollOffset after close = %d, want %d", got, want)
	}
	if model.activeChannelState().composer.replyTo == nil || *model.activeChannelState().composer.replyTo != beforeReply {
		t.Fatalf("replyTo after close = %#v, want %#v", model.activeChannelState().composer.replyTo, beforeReply)
	}
	if got, want := model.focus, focusChat; got != want {
		t.Fatalf("focus after close = %v, want %v", got, want)
	}
}
