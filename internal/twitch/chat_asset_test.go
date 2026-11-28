package twitch_test

import (
	"testing"

	"github.com/worxbend/twi/internal/twitch"
)

const emoteTemplate = "https://static-cdn.jtvnw.net/emoticons/v2/{{id}}/{{format}}/{{theme_mode}}/{{scale}}"

func TestEmoteMetadataImageURL(t *testing.T) {
	tests := []struct {
		name string
		in   twitch.EmoteMetadata
		want string
	}{
		{
			name: "template prefers static, light and 2.0",
			in:   twitch.EmoteMetadata{ID: "25", TemplateURL: emoteTemplate, Formats: []string{"animated", "Static"}, ThemeModes: []string{"dark", "light"}, Scales: []string{"1.0", "2.0", "3.0"}},
			want: "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0",
		},
		{
			name: "template falls back to the first listed value",
			in:   twitch.EmoteMetadata{ID: "25", TemplateURL: emoteTemplate, Formats: []string{" animated "}, ThemeModes: []string{"dark"}, Scales: []string{"3.0"}},
			want: "https://static-cdn.jtvnw.net/emoticons/v2/25/animated/dark/3.0",
		},
		{
			name: "empty option lists use the preferred values",
			in:   twitch.EmoteMetadata{ID: "25", TemplateURL: emoteTemplate},
			want: "https://static-cdn.jtvnw.net/emoticons/v2/25/static/light/2.0",
		},
		{
			name: "missing id falls back to static URLs",
			in:   twitch.EmoteMetadata{TemplateURL: emoteTemplate, ImageURL1X: "one", ImageURL2X: "two"},
			want: "two",
		},
		{
			name: "blank first option disables the template",
			in:   twitch.EmoteMetadata{ID: "25", TemplateURL: emoteTemplate, Formats: []string{" "}, ImageURL1X: "one"},
			want: "one",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.in.ImageURL(); got != tt.want {
				t.Fatalf("ImageURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBadgeMetadataImageURLPrefersMediumThenSmallThenLarge(t *testing.T) {
	tests := []struct {
		name string
		in   twitch.BadgeMetadata
		want string
	}{
		{name: "medium", in: twitch.BadgeMetadata{ImageURL1X: "one", ImageURL2X: " two ", ImageURL4X: "four"}, want: "two"},
		{name: "small when medium is blank", in: twitch.BadgeMetadata{ImageURL1X: " one ", ImageURL2X: " ", ImageURL4X: "four"}, want: "one"},
		{name: "large last", in: twitch.BadgeMetadata{ImageURL4X: " four "}, want: "four"},
		{name: "none", in: twitch.BadgeMetadata{}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.in.ImageURL(); got != tt.want {
				t.Fatalf("ImageURL() = %q, want %q", got, tt.want)
			}
		})
	}
}
