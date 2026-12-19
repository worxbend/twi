package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

func extractSetClipboardPayload(t *testing.T, cmd tea.Cmd) string {
	t.Helper()
	if cmd == nil {
		t.Fatal("command is nil, want tea.SetClipboard command")
	}
	msg := cmd()
	if msg == nil {
		t.Fatal("command produced nil msg, want tea.SetClipboard message")
	}
	if msg == tea.ReadClipboard() || msg == tea.ReadPrimaryClipboard() {
		t.Fatalf("command requested a clipboard read (%#v); clipboard must be write-only", msg)
	}
	wantType := reflect.TypeOf(tea.SetClipboard("")())
	if gotType := reflect.TypeOf(msg); gotType != wantType {
		t.Fatalf("command msg type = %v (%#v), want %v", gotType, msg, wantType)
	}
	return reflect.ValueOf(msg).String()
}

func clipboardHarness(t *testing.T, messages ...twitch.ChatMessage) *shellHarness {
	t.Helper()
	cfg := config.Default()
	cfg.UI.AnimationMode = "off"
	h := newMockHarness(t, "example", cfg, nil)
	h.resize(120, 26)
	harnessSeedSettled(h, messages)
	if len(messages) > 0 {
		h.setReply(replyContextFromMessage(messages[len(messages)-1]))
	}
	return h
}

func TestCopyFromInspectViewWritesSanitizedRedactedClipboard(t *testing.T) {
	oauthSecret := "oauth:" + "fake-copy-token-99"
	querySecret := "secret-query-param-99"
	msg := twitch.ChatMessage{
		ID:          "copy-1",
		Channel:     "example",
		AuthorLogin: "chatter\x1b[31m_one\u202e",
		DisplayName: "ChatterOne",
		Text:        "hello \x1b]52;c;ZXZpbA==\x07" + oauthSecret + " see https://user:pw@example.invalid/docs?access_token=" + querySecret + "!",
	}
	h := clipboardHarness(t, msg)
	h.setComposer("keep my draft")

	if cmd := h.press(tea.KeyPressMsg{Text: "K"}); cmd != nil {
		t.Fatalf("open inspect returned %#v, want nil", cmd)
	}
	if !h.overlayOpen(overlayInspect) {
		t.Fatal("inspect closed, want open")
	}

	cases := []struct {
		key        string
		wantNotice string
		wantPart   string
	}{
		{key: "y", wantNotice: "copied message text", wantPart: "hello "},
		{key: "Y", wantNotice: "copied author login", wantPart: "chatter"},
		{key: "u", wantNotice: "copied message link", wantPart: "https://"},
	}

	for _, tc := range cases {
		t.Run("key_"+tc.key, func(t *testing.T) {
			cmd := h.press(tea.KeyPressMsg{Text: tc.key})
			payload := extractSetClipboardPayload(t, cmd)
			if !strings.Contains(payload, tc.wantPart) {
				t.Fatalf("payload = %q, want substring %q", payload, tc.wantPart)
			}
			if !utf8.ValidString(payload) || textsafe.NeedsSanitizing(payload) {
				t.Fatalf("payload is not display-safe UTF-8: %q", payload)
			}
			for _, secret := range []string{"fake-copy-token-99", querySecret, "user:pw", "\x1b", "\x07", "\u202e"} {
				if strings.Contains(payload, secret) {
					t.Errorf("payload leaked %q: %q", secret, payload)
				}
			}
			if got := h.notice(); got != tc.wantNotice {
				t.Fatalf("notice = %q, want %q", got, tc.wantNotice)
			}
			if status := h.statusLine(); !strings.Contains(status, tc.wantNotice) {
				t.Fatalf("status line %q missing %q", status, tc.wantNotice)
			}
			if !h.overlayOpen(overlayInspect) {
				t.Fatal("copy closed inspect overlay, want it kept open")
			}
			if got := h.composer(); got != "keep my draft" {
				t.Fatalf("composer = %q, want draft preserved", got)
			}
		})
	}
}

func TestCopyFromCommandPalette(t *testing.T) {
	msg := twitch.ChatMessage{
		ID:          "pal-copy-1",
		Channel:     "example",
		AuthorLogin: "nova_dev",
		DisplayName: "Nova",
		Text:        "check https://example.com/first and https://example.com/second oauth:tok-secret",
	}
	h := clipboardHarness(t, msg)

	cases := []struct {
		query      string
		want       string
		wantNotice string
	}{
		{query: "copy message text", want: "check https://example.com/first and https://example.com/second [redacted]", wantNotice: "copied message text"},
		{query: "copy author login", want: "nova_dev", wantNotice: "copied author login"},
		{query: "copy message link", want: "https://example.com/first", wantNotice: "copied message link"},
	}

	for _, tc := range cases {
		t.Run(tc.query, func(t *testing.T) {
			cmd := executePaletteQuery(h, tc.query)
			if h.overlayOpen(overlayPalette) {
				t.Fatal("palette remained open after executing copy command")
			}
			got := extractSetClipboardPayload(t, cmd)
			if got != tc.want {
				t.Fatalf("clipboard payload = %q, want %q", got, tc.want)
			}
			if notice := h.notice(); notice != tc.wantNotice {
				t.Fatalf("notice = %q, want %q", notice, tc.wantNotice)
			}
		})
	}
}

func TestCopyWithoutSelectionOrLinkEmitsNoClipboardCommand(t *testing.T) {
	t.Run("no selected message", func(t *testing.T) {
		h := clipboardHarness(t)
		for _, key := range []string{"y", "Y", "u"} {
			if cmd := h.press(tea.KeyPressMsg{Text: key}); cmd != nil {
				t.Fatalf("key %q with no selection returned command %#v, want nil", key, cmd)
			}
			if got := h.notice(); got != "copy: no message selected" {
				t.Fatalf("notice for %q = %q, want %q", key, got, "copy: no message selected")
			}
		}
	})

	t.Run("message without URL", func(t *testing.T) {
		h := clipboardHarness(t, twitch.ChatMessage{
			ID:          "nolink-1",
			Channel:     "example",
			AuthorLogin: "viewer",
			Text:        "just plain chat",
		})
		if cmd := h.press(tea.KeyPressMsg{Text: "u"}); cmd != nil {
			t.Fatalf("u on linkless message returned %#v, want nil", cmd)
		}
		if got := h.notice(); got != "copy: message has no link" {
			t.Fatalf("notice = %q, want %q", got, "copy: message has no link")
		}
		if cmd := executePaletteQuery(h, "copy message link"); cmd != nil {
			t.Fatalf("palette copy link on linkless message returned %#v, want nil", cmd)
		}
		if got := h.notice(); got != "copy: message has no link" {
			t.Fatalf("palette notice = %q, want %q", got, "copy: message has no link")
		}
	})
}

func TestCopyKeysAreLiteralInComposerEvenWithInspectOpen(t *testing.T) {
	h := clipboardHarness(t, twitch.ChatMessage{
		ID:          "comp-1",
		Channel:     "example",
		AuthorLogin: "viewer",
		Text:        "https://example.com",
	})
	h.press(tea.KeyPressMsg{Text: "K"})
	focusComposerByKey(h)

	for _, r := range []string{"y", "Y", "u"} {
		if cmd := h.press(tea.KeyPressMsg{Text: r}); cmd != nil {
			t.Fatalf("typing %q in composer returned command %#v, want nil", r, cmd)
		}
	}
	if got := h.composer(); got != "yYu" {
		t.Fatalf("composer = %q, want %q", got, "yYu")
	}
}

func TestCopyKeysAreInKeymapHelpAndInspectFooter(t *testing.T) {
	documented := documentedKeys()
	for _, key := range []string{"y", "Y", "u"} {
		if !documented[key] {
			t.Errorf("copy key %q missing from widget.KeyBindings", key)
		}
		if !helpEntriesName(widget.HelpGroupEntries(widget.KeyGroupChat), key) {
			t.Errorf("copy key %q missing from KeyGroupChat expanded help", key)
		}
		if !helpEntriesName(widget.ContextHelpEntries(widget.KeyContextInspect), key) {
			t.Errorf("copy key %q missing from KeyContextInspect footer", key)
		}
	}

	h := clipboardHarness(t, twitch.ChatMessage{ID: "h1", Channel: "example", AuthorLogin: "viewer", Text: "hi"})
	h.press(tea.KeyPressMsg{Text: "K"})
	view := h.view()
	for _, want := range []string{"y copy text", "Y copy author", "u copy link"} {
		if !strings.Contains(view, want) {
			t.Errorf("inspect view footer missing %q:\n%s", want, view)
		}
	}
}

var (
	forbiddenClipboardReadSymbols = []string{
		"ReadClipboard",
		"ReadPrimaryClipboard",
		"RequestClipboard",
		"RequestSystemClipboard",
		"RequestPrimaryClipboard",
	}
	osc52ReadPattern = regexp.MustCompile(`\]52;[^;\x07\x1b\r\n]*;\?`)
)

func findClipboardReadRequest(content string) (string, bool) {
	for _, symbol := range forbiddenClipboardReadSymbols {
		if strings.Contains(content, symbol) {
			return symbol, true
		}
	}
	if match := osc52ReadPattern.FindString(content); match != "" {
		return match, true
	}
	return "", false
}

// TestNoClipboardReadRequestsInProductionCode enforces ADR 0012's write-only
// clipboard rule across the repository: production code may emit OSC 52
// writes via tea.SetClipboard, and must never request clipboard reads.
func TestNoClipboardReadRequestsInProductionCode(t *testing.T) {
	for _, sample := range []string{
		`ansi.RequestClipboard(ansi.SystemClipboard)`,
		`"\x1b]52;c;?\x07"`,
		`"\x1b]52;;?\x1b\\"`,
	} {
		if _, found := findClipboardReadRequest(sample); !found {
			t.Fatalf("clipboard read guard missed %s", sample)
		}
	}
	for _, allowed := range []string{
		`tea.SetClipboard("hello")`,
		`"\x1b]52;c;aGVsbG8=\x07"`,
	} {
		if match, found := findClipboardReadRequest(allowed); found {
			t.Fatalf("clipboard read guard falsely flagged %s via %q", allowed, match)
		}
	}

	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if match, found := findClipboardReadRequest(string(raw)); found {
				t.Errorf("%s references %q; clipboard must stay write-only (ADR 0012)", path, match)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
}
