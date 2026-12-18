package debuglog

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/worxbend/twi/internal/secret"
)

func TestDisabledLoggerWritesNothing(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := New(&buf, Options{})

	logger.Log(context.Background(), "test", slog.String("token", "oauth:secret"))

	if buf.Len() != 0 {
		t.Fatalf("disabled logger wrote %q, want empty", buf.String())
	}
}

func TestLoggerRedactsSecretsAndAvoidsRawAnyDumps(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := New(&buf, Options{
		Enabled: true,
		Secrets: []secret.Secret{
			secret.NewSecret("plain-refresh-secret"),
			secret.NewSecret("client-secret"),
		},
	})

	logger.Log(context.Background(), "redaction.test",
		slog.String("oauth_token", "oauth:access-secret"),
		slog.String("refresh", "plain-refresh-secret"),
		slog.String("auth_header", "Authorization: Bearer bearer-secret"),
		slog.String("callback", "http://127.0.0.1/callback?code=callback-code&state=state-secret&client_secret=client-secret"),
		slog.String("source_url", "https://cdn.example/emote.png?access_token=source-secret"),
		slog.String("userinfo_url", "open https://user:password@example.com/path"),
		slog.Any("raw_struct", struct {
			Token string
		}{Token: "oauth:any-secret"}),
	)

	output := buf.String()
	for _, secret := range []string{
		"oauth:access-secret",
		"access-secret",
		"plain-refresh-secret",
		"bearer-secret",
		"callback-code",
		"state-secret",
		"client-secret",
		"source-secret",
		"user:password",
		"oauth:any-secret",
		"any-secret",
	} {
		if strings.Contains(output, secret) {
			t.Fatalf("debug log leaked %q:\n%s", secret, output)
		}
	}
	for _, want := range []string{`"event":"redaction.test"`, secret.RedactedSecret, `"raw_struct":"<struct { Token string }>"`} {
		if !strings.Contains(output, want) {
			t.Fatalf("debug log missing %q:\n%s", want, output)
		}
	}
}

func TestURLFieldsDoNotIncludeRawSourceURL(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true})

	logger.Log(context.Background(), "url.test", URLFields("source_url", "https://cdn.example/image.png?access_token=source-secret")...)

	output := buf.String()
	if strings.Contains(output, "source-secret") || strings.Contains(output, "image.png?") {
		t.Fatalf("URL fields leaked raw source URL:\n%s", output)
	}
	for _, want := range []string{`"source_url_scheme":"https"`, `"source_url_host":"cdn.example"`, `"source_url_has_credential_marker":true`} {
		if !strings.Contains(output, want) {
			t.Fatalf("URL fields missing %q:\n%s", want, output)
		}
	}
}

// TestContainsCredentialMarker pins the marker vocabulary debug-log URL parts
// are scanned with. Unlike config values, a bare compound key name or the bare
// word "authorization" counts; hyphen spellings and "bearer%20" do not
// (SEC-016, T-079).
func TestContainsCredentialMarker(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		"xoauth:y", "xaccess_tokeny", "xoauth_tokeny", "xrefresh_tokeny", "xclient_secrety",
		"xauthorization_codey", "xcode_verifiery", "xcode_challengey", "xauthorizationy",
		"xbearer y", "xstate=y", "xstate:y", "xcode=y", "xcode:y",
		"OAUTH:Y", "ACCESS_TOKEN", "Authorization", "  bearer y  ", "authorization-code=y",
	} {
		if !containsCredentialMarker(value) {
			t.Errorf("containsCredentialMarker(%q) = false, want true", value)
		}
	}
	for _, value := range []string{
		"", "access-token=y", "refresh-token:y", "client-secret=y", "code-verifier=y",
		"code-challenge=y", "bearer%20y", "x bearer ", "state of the art", "code review",
	} {
		if containsCredentialMarker(value) {
			t.Errorf("containsCredentialMarker(%q) = true, want false", value)
		}
	}
}

// TestLoggerRedactCredentialShapes is the debuglog row of the SEC-016 table.
// The last three rows pin today's over-redaction, which T-183 keeps: a key
// glued to a word, or a value holding a digit, stays a credential.
func TestLoggerRedactCredentialShapes(t *testing.T) {
	t.Parallel()
	logger := New(&bytes.Buffer{}, Options{Enabled: true})
	for _, tc := range []struct{ input, want string }{
		{"access_token=s3cr3t", "access_token=" + secret.RedactedSecret},
		{`oauth:"s3cr3t"`, secret.RedactedSecret},
		{"unicode: y", "unicode: " + secret.RedactedSecret},
		{"status code: 500", "status code: " + secret.RedactedSecret},
		{"statuscode=500", "statuscode=" + secret.RedactedSecret},
	} {
		if got := logger.Redact(tc.input); got != tc.want {
			t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestLoggerRedactRedactsUserinfoAcrossSchemes(t *testing.T) {
	t.Parallel()
	logger := New(&bytes.Buffer{}, Options{Enabled: true})
	for _, tc := range []struct {
		name  string
		input string
	}{
		{"ws", "dial ws://user:secretpass@irc-ws.example:80/ws"},
		{"wss", "dial wss://user:secretpass@eventsub.example/ws"},
		{"irc", "dial irc://user:secretpass@irc.chat.twitch.tv:6667"},
		{"ircs", "dial ircs://user:secretpass@irc.chat.twitch.tv:6697"},
		{"uppercase wss", "dial WSS://user:secretpass@eventsub.example/ws"},
		{"trailing punctuation", "dial (ircs://user:secretpass@irc.example:6697)."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := logger.Redact(tc.input)
			if strings.Contains(got, "secretpass") || strings.Contains(got, "user:secretpass") {
				t.Fatalf("Redact(%q) = %q, leaked userinfo", tc.input, got)
			}
			if !strings.Contains(got, "%3Credacted%3E@") {
				t.Fatalf("Redact(%q) = %q, want redacted userinfo", tc.input, got)
			}
		})
	}
	for _, clean := range []string{
		"wss://eventsub.wss.twitch.tv/ws",
		"ircs://irc.chat.twitch.tv:6697",
	} {
		if got := logger.Redact(clean); got != clean {
			t.Errorf("Redact(%q) = %q, want credential-free URL unchanged", clean, got)
		}
	}
}
