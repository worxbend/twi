package debuglog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// tokenValuer is a slog.LogValuer that resolves to a group holding a token.
type tokenValuer struct{ token string }

func (v tokenValuer) LogValue() slog.Value {
	return slog.GroupValue(slog.String("authorization", "Bearer "+v.token), slog.Int("attempt", 2))
}

// TestLoggerSanitizesNestedAttrs covers the attribute shapes a caller can
// hand Log besides plain strings: groups, nested groups, errors inside
// slog.Any, a LogValuer and nil. Every string reached is redacted, a group
// child with no key is dropped, and other values keep their kind.
func TestLoggerSanitizesNestedAttrs(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := New(&buf, Options{Enabled: true, Secrets: []secret.Secret{secret.NewSecret("explicit-secret-value")}})
	logger.Log(context.Background(), "attrs.test",
		slog.Group("request",
			slog.String("token", "oauth:group-secret"),
			slog.String("", "keyless-secret"),
			slog.Group("nested",
				slog.String("refresh", "explicit-secret-value"),
				slog.Any("err", errors.New("refresh failed: access_token=nested-error-secret")),
			),
		),
		slog.Any("failure", fmt.Errorf("dial: %w", errors.New("rejected oauth:wrapped-error-secret"))),
		slog.Any("valuer", tokenValuer{token: "valuer-secret"}),
		slog.Any("missing", nil),
		slog.Int("count", 3),
	)
	output := buf.String()
	for _, leaked := range []string{
		"group-secret", "keyless-secret", "explicit-secret-value", "nested-error-secret", "wrapped-error-secret", "valuer-secret",
	} {
		if strings.Contains(output, leaked) {
			t.Fatalf("debug log leaked %q:\n%s", leaked, output)
		}
	}
	var record map[string]any
	if err := json.Unmarshal(buf.Bytes(), &record); err != nil {
		t.Fatalf("debug record %q: %v", output, err)
	}
	redacted := secret.RedactedSecret
	for path, want := range map[string]any{
		"request.token":          redacted,
		"request.nested.refresh": redacted,
		"request.nested.err":     "refresh failed: access_token=" + redacted,
		"failure":                "dial: rejected " + redacted,
		"valuer.authorization":   "Bearer " + redacted,
		"valuer.attempt":         float64(2),
		"missing":                "",
		"count":                  float64(3),
	} {
		if got := recordField(record, path); got != want {
			t.Errorf("%s = %#v, want %#v\n%s", path, got, want, output)
		}
	}
}

// recordField follows a dotted path through a decoded JSON record.
func recordField(record map[string]any, path string) any {
	var value any = record
	for key := range strings.SplitSeq(path, ".") {
		group, _ := value.(map[string]any)
		value = group[key]
	}
	return value
}
