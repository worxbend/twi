package twitch_test

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

func TestNormalizeIRCOAuthToken(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{name: "bare token gains the prefix", in: "abc123", want: "oauth:abc123"},
		{name: "prefixed token is unchanged", in: "oauth:abc123", want: "oauth:abc123"},
		{name: "prefix match ignores case and keeps it", in: "OAuth:abc123", want: "OAuth:abc123"},
		{name: "surrounding whitespace is trimmed", in: "  abc123\n", want: "oauth:abc123"},
		{name: "whitespace around a prefixed token is trimmed", in: " oauth:abc123 ", want: "oauth:abc123"},
		{name: "blank stays blank", in: "", want: ""},
		{name: "whitespace only becomes blank", in: " \t ", want: ""},
		{name: "prefix alone is kept as is", in: "oauth:", want: "oauth:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := twitch.NormalizeIRCOAuthToken(tt.in); got != tt.want {
				t.Fatalf("NormalizeIRCOAuthToken(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestBareAccessToken(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{name: "bare token is unchanged", in: "abc123", want: "abc123"},
		{name: "prefix is stripped", in: "oauth:abc123", want: "abc123"},
		{name: "prefix match ignores case", in: "OAuth:abc123", want: "abc123"},
		{name: "whitespace around token and body is trimmed", in: " oauth: abc123\n", want: "abc123"},
		{name: "other prefix is kept", in: "bearer:abc123", want: "bearer:abc123"},
		{name: "blank stays blank", in: "", want: ""},
		{name: "prefix alone becomes blank", in: "oauth:", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := twitch.BareAccessToken(tt.in); got != tt.want {
				t.Fatalf("BareAccessToken(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestIsMentionRune(t *testing.T) {
	tests := []struct {
		name string
		r    rune
		want bool
	}{
		{name: "lower letter", r: 'a', want: true},
		{name: "upper letter", r: 'Z', want: true},
		{name: "digit", r: '7', want: true},
		{name: "underscore", r: '_', want: true},
		// unicode.IsLetter accepts any script, wider than Twitch's ASCII logins.
		{name: "non-ascii letter", r: 'é', want: true},
		{name: "hyphen", r: '-', want: false},
		{name: "at sign", r: '@', want: false},
		{name: "space", r: ' ', want: false},
		{name: "dot", r: '.', want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := twitch.IsMentionRune(tt.r); got != tt.want {
				t.Fatalf("IsMentionRune(%q) = %v, want %v", tt.r, got, tt.want)
			}
		})
	}
}

func TestChatMessageAuthorIdentity(t *testing.T) {
	tests := []struct {
		name      string
		message   twitch.ChatMessage
		key       string
		label     string
		hasAuthor bool
	}{
		{name: "login only", message: twitch.ChatMessage{AuthorLogin: "alice"}, key: "alice", label: "alice", hasAuthor: true},
		{name: "id only", message: twitch.ChatMessage{AuthorID: "1001"}, key: "1001", label: "", hasAuthor: true},
		{name: "display name only", message: twitch.ChatMessage{DisplayName: "Viewer"}, key: "Viewer", label: "Viewer", hasAuthor: true},
		{name: "id wins over display name", message: twitch.ChatMessage{AuthorID: "1001", DisplayName: "Viewer"}, key: "1001", label: "Viewer", hasAuthor: true},
		{name: "all three", message: twitch.ChatMessage{AuthorLogin: "alice", AuthorID: "1001", DisplayName: "Alice"}, key: "alice", label: "Alice", hasAuthor: true},
		{name: "fields are trimmed", message: twitch.ChatMessage{AuthorLogin: " alice ", DisplayName: " Alice "}, key: "alice", label: "Alice", hasAuthor: true},
		{name: "whitespace login is blank", message: twitch.ChatMessage{AuthorLogin: "  ", AuthorID: "1001"}, key: "1001", label: "", hasAuthor: true},
		{name: "whitespace display name falls back to login", message: twitch.ChatMessage{AuthorLogin: "alice", DisplayName: "  "}, key: "alice", label: "alice", hasAuthor: true},
		{name: "key keeps case", message: twitch.ChatMessage{AuthorLogin: "İvy"}, key: "İvy", label: "İvy", hasAuthor: true},
		{name: "notice with author", message: twitch.ChatMessage{Type: twitch.MessageTypeNotice, AuthorLogin: "alice"}, key: "alice", label: "alice", hasAuthor: false},
		{name: "system", message: twitch.ChatMessage{Type: twitch.MessageTypeSystem, AuthorLogin: "twi"}, key: "twi", label: "twi", hasAuthor: false},
		{name: "anonymous", message: twitch.ChatMessage{Type: twitch.MessageTypeChat}, key: "", label: "", hasAuthor: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.message.AuthorKey(); got != tt.key {
				t.Errorf("AuthorKey() = %q, want %q", got, tt.key)
			}
			if got := tt.message.AuthorLabel(); got != tt.label {
				t.Errorf("AuthorLabel() = %q, want %q", got, tt.label)
			}
			if got := tt.message.HasAuthor(); got != tt.hasAuthor {
				t.Errorf("HasAuthor() = %v, want %v", got, tt.hasAuthor)
			}
		})
	}
}

func TestEmoteAssetRef(t *testing.T) {
	tests := []struct {
		name, id string
		want     twitch.AssetRef
	}{
		{name: "id gets the static CDN url", id: "25", want: twitch.AssetRef{Kind: twitch.AssetKindTwitchEmote, ID: "25", URL: "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0"}},
		{name: "whitespace is trimmed", id: " emotesv2_ab \n", want: twitch.AssetRef{Kind: twitch.AssetKindTwitchEmote, ID: "emotesv2_ab", URL: "https://static-cdn.jtvnw.net/emoticons/v2/emotesv2_ab/static/light/2.0"}},
		{name: "blank id has no url", id: "  ", want: twitch.AssetRef{Kind: twitch.AssetKindTwitchEmote}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := twitch.EmoteAssetRef(tt.id)
			if got != tt.want {
				t.Fatalf("EmoteAssetRef(%q) = %#v, want %#v", tt.id, got, tt.want)
			}
			if got.URL == "" {
				return
			}
			if _, id, ok := twitch.StaticEmoteCDNURL(got.URL); !ok || id != got.ID {
				t.Fatalf("StaticEmoteCDNURL(%q) = (%q, %v), want the ref ID %q back", got.URL, id, ok, got.ID)
			}
		})
	}
}

func TestStaticEmoteCDNURL(t *testing.T) {
	const base = "https://static-cdn.jtvnw.net/emoticons/v2/25/default/dark/1.0"
	tests := []struct {
		name, in, wantURL, wantID string
		wantOK                    bool
	}{
		{name: "emote url", in: base, wantURL: base, wantID: "25", wantOK: true},
		{name: "fragment is dropped", in: base + "#frag", wantURL: base, wantID: "25", wantOK: true},
		{name: "whitespace is trimmed", in: "  " + base + " ", wantURL: base, wantID: "25", wantOK: true},
		{name: "host and scheme ignore case", in: "HTTPS://Static-CDN.jtvnw.net/emoticons/v2/25/x", wantURL: "https://Static-CDN.jtvnw.net/emoticons/v2/25/x", wantID: "25", wantOK: true},
		{name: "escaped id is unescaped", in: "https://static-cdn.jtvnw.net/emoticons/v2/emotesv2_ab%20c/x", wantURL: "https://static-cdn.jtvnw.net/emoticons/v2/emotesv2_ab%20c/x", wantID: "emotesv2_ab c", wantOK: true},
		{name: "blank", in: "", wantOK: false},
		{name: "http is rejected", in: "http://static-cdn.jtvnw.net/emoticons/v2/25/x", wantOK: false},
		{name: "other host is rejected", in: "https://example.com/emoticons/v2/25/x", wantOK: false},
		{name: "non emote path is rejected", in: "https://static-cdn.jtvnw.net/badges/v1/25/1", wantOK: false},
		{name: "path too short", in: "https://static-cdn.jtvnw.net/emoticons/v2", wantOK: false},
		{name: "escaped slash in id is rejected", in: "https://static-cdn.jtvnw.net/emoticons/v2/a%2Fb/x", wantOK: false},
		{name: "blank id is rejected", in: "https://static-cdn.jtvnw.net/emoticons/v2/%20/x", wantOK: false},
		{name: "unparsable url", in: "https://static-cdn.jtvnw.net/%zz", wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, gotID, gotOK := twitch.StaticEmoteCDNURL(tt.in)
			if gotURL != tt.wantURL || gotID != tt.wantID || gotOK != tt.wantOK {
				t.Fatalf("StaticEmoteCDNURL(%q) = (%q, %q, %v), want (%q, %q, %v)", tt.in, gotURL, gotID, gotOK, tt.wantURL, tt.wantID, tt.wantOK)
			}
		})
	}
}
