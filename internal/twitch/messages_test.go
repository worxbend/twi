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

func TestIsLoginRune(t *testing.T) {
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
			if got := twitch.IsLoginRune(tt.r); got != tt.want {
				t.Fatalf("IsLoginRune(%q) = %v, want %v", tt.r, got, tt.want)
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
