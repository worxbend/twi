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
