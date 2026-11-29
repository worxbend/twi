package twitch_test

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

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
