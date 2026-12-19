package widget

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/worxbend/twi/internal/textsafe"
	"github.com/worxbend/twi/internal/twitch"
)

func TestCopyPayloadSanitizesAndRedactsEveryTarget(t *testing.T) {
	oauthSecret := "oauth:" + "super-secret-token-value"
	bearerSecret := "Bearer " + "bearer-secret-value"
	querySecret := "query-secret-value"
	userPass := "alice:hunter2"
	hostile := "\x1b[31m\x1b]52;c;ZXZpbA==\x07\x9b\u202e\u2066\u061c\u2028\u2029\xff"

	msg := twitch.ChatMessage{
		ID:          "m-hostile",
		Channel:     "example",
		AuthorLogin: "viewer" + hostile + "_login",
		DisplayName: "Viewer",
		Text:        "hello " + hostile + oauthSecret + " " + bearerSecret + " oa\x07uth:split-secret https://" + userPass + "@example.invalid/cb?access_token=" + querySecret + "!",
	}

	cases := []struct {
		name       string
		target     CopyTarget
		wantNotice string
		wantSubstr string
	}{
		{name: "text", target: CopyTargetText, wantNotice: "copied message text", wantSubstr: "hello "},
		{name: "author", target: CopyTargetAuthor, wantNotice: "copied author login", wantSubstr: "viewer"},
		{name: "link", target: CopyTargetLink, wantNotice: "copied message link", wantSubstr: "https://"},
	}

	forbidden := []string{
		"super-secret-token-value", "bearer-secret-value", "split-secret", "hunter2", querySecret,
		"\x1b", "\x07", "\x9b", "\u202e", "\u2066", "\u061c", "\u2028", "\u2029",
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload, notice, ok := CopyPayload(msg, tc.target)
			if !ok || notice != tc.wantNotice {
				t.Fatalf("CopyPayload(%s) = (%q, %q, %v), want notice %q and ok=true", tc.name, payload, notice, ok, tc.wantNotice)
			}
			if !strings.Contains(payload, tc.wantSubstr) {
				t.Fatalf("payload = %q, want substring %q", payload, tc.wantSubstr)
			}
			if !utf8.ValidString(payload) || textsafe.NeedsSanitizing(payload) {
				t.Fatalf("payload is not display-safe UTF-8: %q", payload)
			}
			for _, bad := range forbidden {
				if strings.Contains(payload, bad) {
					t.Errorf("payload leaked %q: %q", bad, payload)
				}
			}
		})
	}
}

func TestFirstMessageURLSelectionAndExclusions(t *testing.T) {
	tests := []struct {
		name    string
		message twitch.ChatMessage
		want    string
		wantOK  bool
	}{
		{
			name:    "first of multiple URLs with trailing punctuation",
			message: twitch.ChatMessage{Text: "see https://example.com/one., and https://example.com/two"},
			want:    "https://example.com/one",
			wantOK:  true,
		},
		{
			name:    "balanced parentheses kept while outer wrapper trimmed",
			message: twitch.ChatMessage{Text: "(https://en.wikipedia.org/wiki/Go_(programming_language))."},
			want:    "https://en.wikipedia.org/wiki/Go_(programming_language)",
			wantOK:  true,
		},
		{
			name:    "bare scheme without host skipped for next valid URL",
			message: twitch.ChatMessage{Text: "bad https:// and good HTTP://example.org/docs?a=1!"},
			want:    "HTTP://example.org/docs?a=1",
			wantOK:  true,
		},
		{
			name: "fragments fallback when text empty",
			message: twitch.ChatMessage{
				Fragments: []twitch.MessageFragment{{Type: twitch.FragmentText, Text: "read https://example.net/guide"}},
			},
			want:   "https://example.net/guide",
			wantOK: true,
		},
		{
			name: "ignores asset CDN URLs and raw tags",
			message: twitch.ChatMessage{
				Text:    "Kappa no link here",
				Emotes:  []twitch.Emote{{ID: "25", Name: "Kappa", Ref: twitch.AssetRef{URL: "https://cdn.example.invalid/emote.png"}}},
				Badges:  []twitch.Badge{{SetID: "mod", ID: "1", Ref: twitch.AssetRef{URL: "https://cdn.example.invalid/badge.png"}}},
				RawTags: map[string]string{"url": "https://raw-tag.example.invalid/ignored"},
			},
			wantOK: false,
		},
		{
			name:    "deleted message exposes no URL",
			message: twitch.ChatMessage{Text: "https://example.com/deleted", Deleted: true},
			wantOK:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FirstMessageURL(tc.message)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("FirstMessageURL() = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestCopyPayloadHandlesDeletedAndMissingFields(t *testing.T) {
	deleted := twitch.ChatMessage{ID: "d1", AuthorLogin: "mod_target", Text: "removed https://example.com", Deleted: true}
	if payload, notice, ok := CopyPayload(deleted, CopyTargetText); ok || payload != "" || notice != "copy: message deleted" {
		t.Fatalf("deleted text = (%q, %q, %v)", payload, notice, ok)
	}
	if payload, notice, ok := CopyPayload(deleted, CopyTargetLink); ok || payload != "" || notice != "copy: message deleted" {
		t.Fatalf("deleted link = (%q, %q, %v)", payload, notice, ok)
	}
	if payload, notice, ok := CopyPayload(deleted, CopyTargetAuthor); !ok || payload != "mod_target" || notice != "copied author login" {
		t.Fatalf("deleted author = (%q, %q, %v)", payload, notice, ok)
	}

	empty := twitch.ChatMessage{ID: "e1"}
	for _, tc := range []struct {
		target CopyTarget
		want   string
	}{
		{CopyTargetText, "copy: message has no text"},
		{CopyTargetAuthor, "copy: message has no author"},
		{CopyTargetLink, "copy: message has no link"},
	} {
		if payload, notice, ok := CopyPayload(empty, tc.target); ok || payload != "" || notice != tc.want {
			t.Fatalf("empty target %d = (%q, %q, %v), want (\"\", %q, false)", tc.target, payload, notice, ok, tc.want)
		}
	}
}

func TestInspectFieldsIncludesRedactedLinkOnlyWhenPresent(t *testing.T) {
	withLink := twitch.ChatMessage{
		ID:          "m-link",
		Channel:     "alpha",
		AuthorLogin: "alice",
		Text:        "docs https://alice:pass@example.com/guide?access_token=tok123",
	}
	fields := InspectFields(withLink, nil, 99)
	found := false
	for _, f := range fields {
		if f.Key == "link" {
			found = true
			if strings.Contains(f.Value, "pass") || strings.Contains(f.Value, "tok123") {
				t.Fatalf("inspect link field leaked secret: %q", f.Value)
			}
			if !strings.Contains(f.Value, "https://") {
				t.Fatalf("inspect link field = %q, want URL", f.Value)
			}
		}
	}
	if !found {
		t.Fatalf("InspectFields omitted link field: %+v", fields)
	}
}

func TestCopyAndInspectRedactIPv6URLCredentials(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{name: "bare ipv6 host", text: "connect https://alice:supersecret@[::1]"},
		{name: "bracketed ipv6 host", text: "connect [https://alice:supersecret@[::1]]"},
		{name: "punctuated ipv6 host", text: "connect https://alice:supersecret@[::1]!"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := twitch.ChatMessage{
				ID:          "m-ipv6",
				Channel:     "alpha",
				AuthorLogin: "alice",
				Text:        tc.text,
			}

			link, ok := FirstMessageURL(msg)
			if !ok {
				t.Fatalf("FirstMessageURL(%q) = false, want true", tc.text)
			}
			if strings.Contains(link, "supersecret") || strings.Contains(link, "alice:") {
				t.Fatalf("FirstMessageURL leaked credentials: %q", link)
			}
			if !strings.Contains(link, "@[::1]") {
				t.Fatalf("FirstMessageURL = %q, want IPv6 host preserved", link)
			}

			for _, target := range []CopyTarget{CopyTargetText, CopyTargetLink} {
				payload, _, ok := CopyPayload(msg, target)
				if !ok {
					t.Fatalf("CopyPayload(target=%d) = false, want true", target)
				}
				if strings.Contains(payload, "supersecret") || strings.Contains(payload, "alice:") {
					t.Fatalf("CopyPayload(target=%d) leaked credentials: %q", target, payload)
				}
				if !strings.Contains(payload, "@[::1]") {
					t.Fatalf("CopyPayload(target=%d) = %q, want IPv6 host preserved", target, payload)
				}
			}

			var inspectLink string
			for _, f := range InspectFields(msg, nil, 99) {
				if f.Key == "link" {
					inspectLink = f.Value
				}
			}
			if inspectLink == "" {
				t.Fatal("InspectFields omitted link row for IPv6 URL")
			}
			if strings.Contains(inspectLink, "supersecret") || strings.Contains(inspectLink, "alice:") {
				t.Fatalf("InspectFields link leaked credentials: %q", inspectLink)
			}
		})
	}
}
