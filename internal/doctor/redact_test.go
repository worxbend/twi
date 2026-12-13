package doctor

import (
	"testing"

	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/secret"
)

// TestSensitiveRedactorRedactsConfiguredCredentials pins which configured
// values doctor output hides: the OAuth token with and without its "oauth:"
// prefix (also when spaced or padded), the refresh token and the client
// secret, each as "[redacted]".
func TestSensitiveRedactorRedactsConfiguredCredentials(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, token, input, want string }{
		{
			name:  "prefixed token",
			token: " oauth:tokbody123 ",
			input: "a tokbody123 b oauth:tokbody123 refreshval clientval",
			want:  "a [redacted] b [redacted] [redacted] [redacted]",
		},
		{
			name:  "spaced prefix",
			token: "oauth: spaced99",
			input: "got spaced99 back",
			want:  "got [redacted] back",
		},
		{
			name:  "bare token",
			token: "baretoken77",
			input: "token baretoken77 refused",
			want:  "token [redacted] refused",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Twitch.OAuthToken = secret.NewSecret(tc.token)
			cfg.Twitch.RefreshToken = "refreshval"
			cfg.Twitch.ClientSecret = "clientval"
			if got := sensitiveRedactor(cfg).Redact(tc.input); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

// TestSensitiveRedactorCredentialShapes is the doctor row of the SEC-016
// table. The last three rows pin today's over-redaction, which T-183 keeps.
func TestSensitiveRedactorCredentialShapes(t *testing.T) {
	t.Parallel()
	redactor := sensitiveRedactor(config.Default())
	for _, tc := range []struct{ input, want string }{
		{"access_token=s3cr3t", "access_token=[redacted]"},
		{`oauth:"s3cr3t"`, "[redacted]"},
		{"unicode: y", "unicode: [redacted]"},
		{"status code: 500", "status code: [redacted]"},
		{"statuscode=500", "statuscode=[redacted]"},
	} {
		if got := redactor.Redact(tc.input); got != tc.want {
			t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
