package secret

import (
	"fmt"
	"strings"
	"testing"
)

// TestSecretFormatsRedacted covers every formatting and encoding path of a
// bare Secret; auth's TokenSet tests cover a Secret inside a struct.
func TestSecretFormatsRedacted(t *testing.T) {
	const raw = "oauth:kernel-secret"
	value := NewSecret(raw)
	encodedJSON, err := value.MarshalJSON() // json.Marshal would escape the marker's angle brackets
	if err != nil {
		t.Fatalf("MarshalJSON returned error: %v", err)
	}
	encodedText, err := value.MarshalText()
	if err != nil {
		t.Fatalf("MarshalText returned error: %v", err)
	}
	for _, formatted := range []string{
		fmt.Sprint(value), fmt.Sprintf("%v", value), fmt.Sprintf("%#v", value),
		fmt.Sprintf("%q", value), string(encodedJSON), string(encodedText),
	} {
		if strings.Contains(formatted, "kernel-secret") || !strings.Contains(formatted, RedactedSecret) {
			t.Errorf("formatted = %q, want the redaction marker and no raw value", formatted)
		}
	}
	if !value.Present() || value.Reveal() != raw {
		t.Errorf("Present/Reveal = %v/%q, want true/%q", value.Present(), value.Reveal(), raw)
	}
	if blank := NewSecret("  "); blank.Present() || blank.String() != "" {
		t.Errorf("blank secret Present/String = %v/%q, want false/empty", blank.Present(), blank.String())
	}
}

// TestSecretGoStringNeverLeaks pins %#v, which prints Go syntax and so is
// the verb most likely to end up in a debug dump. It must name this package
// and never print the raw value, also when the Secret sits inside a
// container.
func TestSecretGoStringNeverLeaks(t *testing.T) {
	value := NewSecret("oauth:gostring-secret")
	holder := struct{ Token Secret }{Token: value}
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"value", fmt.Sprintf("%#v", value), "secret.Secret(<redacted>)"},
		{"pointer", fmt.Sprintf("%#v", &value), "secret.Secret(<redacted>)"},
		{"blank", fmt.Sprintf("%#v", NewSecret(" ")), `secret.Secret("")`},
		{"slice", fmt.Sprintf("%#v", []Secret{value}), "[]secret.Secret{secret.Secret(<redacted>)}"},
		{"struct field", fmt.Sprintf("%#v", holder), "struct { Token secret.Secret }{Token:secret.Secret(<redacted>)}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if strings.Contains(tt.got, "gostring-secret") || tt.got != tt.want {
				t.Errorf("%%#v = %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestRedactorRedactsPatternsAndExplicitSecrets(t *testing.T) {
	redactor := NewRedactor(
		NewSecret("oauth:explicit-access"),
		NewSecret("refresh-explicit"),
		NewSecret("client-secret"),
		NewSecret("state-secret"),
		NewSecret("https://id.example/authorize?client_id=client-id&state=state-secret"),
	)
	text := strings.Join([]string{
		"oauth:explicit-access",
		"explicit-access",
		"Bearer bearer-secret",
		"access_token=query-access",
		"refresh_token=refresh-explicit",
		"client_secret=client-secret",
		"state=state-secret",
		"code=callback-code",
		"code_verifier=verifier-secret",
		"https://id.example/authorize?client_id=client-id&state=state-secret",
	}, " ")

	got := redactor.Redact(text)
	for _, raw := range []string{
		"oauth:explicit-access",
		"explicit-access",
		"bearer-secret",
		"query-access",
		"refresh-explicit",
		"client-secret",
		"state-secret",
		"callback-code",
		"verifier-secret",
		"https://id.example",
	} {
		if strings.Contains(got, raw) {
			t.Fatalf("redacted text leaked %q: %s", raw, got)
		}
	}
	if strings.Count(got, RedactedSecret) < 8 {
		t.Fatalf("redacted text = %q, want redaction markers", got)
	}
}

// TestRedactorCoversQuotedOAuthTokens pins the quoted form, which the IRC
// transport used to compensate for with a second pattern of its own.
//
// Twitch's IRC errors quote the token. The unquoted pattern deliberately stops
// at a quote so a token embedded in JSON does not swallow its own closing
// delimiter, which means the quoted form needs a rule of its own -- and having
// that rule live only in the transport is how the two drifted apart.
func TestRedactorCoversQuotedOAuthTokens(t *testing.T) {
	const secret = "s3cr3t-token-value"
	for name, input := range map[string]string{
		"double quoted": `login failed for oauth:"` + secret + `"`,
		"single quoted": `login failed for oauth:'` + secret + `'`,
		"unquoted":      `login failed for oauth:` + secret,
		"json embedded": `{"token":"oauth:` + secret + `"}`,
	} {
		if got := NewRedactor().Redact(input); strings.Contains(got, secret) {
			t.Errorf("%s: Redact(%q) = %q, still contains the token", name, input, got)
		}
	}
}

// TestRedactorPlaceholderIsConfigurable covers WithPlaceholder, which exists so
// a surface can adopt these patterns without changing the marker its output
// already prints -- previously the reason such surfaces kept their own copy of
// the patterns.
func TestRedactorPlaceholderIsConfigurable(t *testing.T) {
	got := NewRedactor().WithPlaceholder("[redacted]").Redact("token oauth:abc123 here")
	if strings.Contains(got, "abc123") {
		t.Fatalf("Redact leaked the token: %q", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Errorf("Redact = %q, want the configured [redacted] marker", got)
	}
	if strings.Contains(got, RedactedSecret) {
		t.Errorf("Redact = %q, want the configured marker instead of the default", got)
	}
}

// TestRedactorKeepsProseAfterCodeAndStateWords pins T-183: "code" and "state"
// are also English words, and the redactor used to eat the word after them,
// turning "exchange Twitch OAuth code: Twitch returned HTTP 400" into
// "code: <redacted> returned HTTP 400".
func TestRedactorKeepsProseAfterCodeAndStateWords(t *testing.T) {
	for _, prose := range []string{
		"exchange Twitch OAuth code: Twitch returned HTTP 400",
		"exchange Twitch OAuth code: token response did not include an access token",
		"chat connection state: connected",
		"OAuth State: mismatch",
	} {
		if got := NewRedactor().Redact(prose); got != prose {
			t.Errorf("Redact(%q) = %q, want the prose unchanged", prose, got)
		}
	}
}

// TestRedactorRedactsEveryCredentialKeyForm guards the T-183 fix from the
// other side: only a bare "code"/"state" word followed by ": " and a plain
// word reads as prose. Every other spelling of a credential key still has its
// value removed, including values made only of letters.
func TestRedactorRedactsEveryCredentialKeyForm(t *testing.T) {
	keys := []string{
		"access_token", "access-token", "oauth_token", "oauth-token",
		"refresh_token", "refresh-token", "client_secret", "client-secret",
		"authorization_code", "code_verifier", "code_challenge",
		"device_code", "state", "code", "CODE", "State",
	}
	forms := []struct {
		name   string
		format func(key, value string) string
	}{
		{"query", func(k, v string) string { return "https://id.example/cb?" + k + "=" + v + "&scope=chat" }},
		{"equals", func(k, v string) string { return k + "=" + v }},
		{"spaced equals", func(k, v string) string { return k + " = " + v }},
		{"tight colon", func(k, v string) string { return k + ":" + v }},
		{"json", func(k, v string) string { return `{"` + k + `":"` + v + `"}` }},
		{"spaced json", func(k, v string) string { return `{"` + k + `": "` + v + `"}` }},
		{"single quoted", func(k, v string) string { return `'` + k + `': '` + v + `'` }},
		{"quoted value", func(k, v string) string { return k + `: "` + v + `"` }},
		{"quoted key", func(k, v string) string { return `"` + k + `": ` + v }},
	}
	for _, value := range []string{"s3cretvalue42", "lettersonlysecret"} {
		for _, key := range keys {
			for _, form := range forms {
				input := form.format(key, value)
				if got := NewRedactor().Redact(input); strings.Contains(got, value) {
					t.Errorf("%s %s: Redact(%q) = %q, still contains the value", form.name, key, input, got)
				}
			}
		}
	}
}

// TestRedactorRedactsColonSpaceValuesThatAreNotPlainWords covers the one
// separator the prose rule touches. After "code: " or "state: ", a value that
// is not a plain word is still a credential, and so is any value after a
// compound or distinctive key.
func TestRedactorRedactsColonSpaceValuesThatAreNotPlainWords(t *testing.T) {
	for _, tc := range []struct{ input, secret string }{
		{"code: s3cretvalue42", "s3cretvalue42"},
		{"state: 9f86d081884c7d65", "9f86d081884c7d65"},
		{"code: callback-code", "callback-code"},
		{"code: abc/def", "abc/def"},
		{"device_code: lettersonly", "lettersonly"},
		{"authcode: lettersonly", "lettersonly"},
		{"access_token: lettersonly", "lettersonly"},
		{"refresh_token: lettersonly", "lettersonly"},
		{"client_secret: lettersonly", "lettersonly"},
		{"authorization_code: lettersonly", "lettersonly"},
		{"code_verifier: lettersonly", "lettersonly"},
		{"OAuth code: code=lettersonly", "lettersonly"},
		{`{"note": "code: lettersonly"}`, "lettersonly"},
		{`'state: lettersonly'`, "lettersonly"},
	} {
		if got := NewRedactor().Redact(tc.input); strings.Contains(got, tc.secret) {
			t.Errorf("Redact(%q) = %q, still contains %q", tc.input, got, tc.secret)
		}
	}
}

// TestRedactorCredentialShapes is the Redactor row of the SEC-016 table. The
// last three rows pin today's over-redaction, which the T-183 prose rule keeps
// on purpose: a key glued to a word ("authcode", "unicode") and a value
// holding a digit both stay credentials.
func TestRedactorCredentialShapes(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"access_token=s3cr3t", "access_token=" + RedactedSecret},
		{`oauth:"s3cr3t"`, RedactedSecret},
		{"unicode: y", "unicode: " + RedactedSecret},
		{"status code: 500", "status code: " + RedactedSecret},
		{"statuscode=500", "statuscode=" + RedactedSecret},
	} {
		if got := NewRedactor().Redact(tc.input); got != tc.want {
			t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestRedactorRedactsAuthorizationBearerHeader(t *testing.T) {
	const token = "headertokenfixture"
	got := NewRedactor().Redact("Authorization: Bearer " + token)
	if got != "Authorization: Bearer "+RedactedSecret {
		t.Fatalf("Redact = %q, want the bearer token replaced and the header kept", got)
	}
}

// TestRedactorRedactsAuthorizationOAuthHeader pins T-197: Twitch's validate
// endpoint takes "Authorization: OAuth <token>", and only the debug log used
// to know that form. The rows where want equals input are prose the header
// rule must leave alone.
func TestRedactorRedactsAuthorizationOAuthHeader(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"header", "Authorization: OAuth abc", "Authorization: OAuth " + RedactedSecret},
		{"lower case", "authorization: oauth abc", "authorization: oauth " + RedactedSecret},
		{"no space after colon", "Authorization:OAuth abc", "Authorization:OAuth " + RedactedSecret},
		{"quoted header", `"Authorization: OAuth abc"`, `"Authorization: OAuth ` + RedactedSecret + `"`},
		{"curl flag", `-H 'Authorization: OAuth abc' https://id.twitch.tv/oauth2/validate`, `-H 'Authorization: OAuth ` + RedactedSecret + `' https://id.twitch.tv/oauth2/validate`},
		{"json", `{"Authorization":"OAuth abc"}`, `{"Authorization":"OAuth ` + RedactedSecret + `"}`},
		{"spaced json", `{"Authorization": "OAuth abc"}`, `{"Authorization": "OAuth ` + RedactedSecret + `"}`},
		{"single quoted json", `{'authorization': 'oauth abc'}`, `{'authorization': 'oauth ` + RedactedSecret + `'}`},
		{"oauth prose", "OAuth token invalid; run twi login for required capability", "OAuth token invalid; run twi login for required capability"},
		{"code prose", "exchange Twitch OAuth code: Twitch returned HTTP 400", "exchange Twitch OAuth code: Twitch returned HTTP 400"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewRedactor().Redact(tc.input); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestRedactorRedactDisplayStripsControlsBeforeRedacting(t *testing.T) {
	redactor := NewRedactor(NewSecret("splitsecret"))
	got := redactor.RedactDisplay("bad \x1b]0;title\x07 split\x1bsecret")
	if strings.ContainsAny(got, "\x1b\x07") {
		t.Fatalf("RedactDisplay = %q, want terminal controls removed", got)
	}
	if strings.Contains(got, "splitsecret") {
		t.Fatalf("RedactDisplay = %q, an escape byte split the secret past the redactor", got)
	}
	if !strings.Contains(got, RedactedSecret) {
		t.Fatalf("RedactDisplay = %q, want the secret redacted", got)
	}
}

func TestRedactorWithPreservesPlaceholder(t *testing.T) {
	redactor := NewRedactor().WithPlaceholder("[redacted]").With(NewSecret("tok"))
	if got := redactor.Redact("tok"); got != "[redacted]" {
		t.Fatalf("Redact(\"tok\") = %q, want %q", got, "[redacted]")
	}
	if got := redactor.Redact("tok and oauth:other"); got != "[redacted] and [redacted]" {
		t.Fatalf("Redact with secret and pattern = %q, want %q", got, "[redacted] and [redacted]")
	}
}

func TestRedactorRedactsURLEncodedBearerAndAuthorizationParams(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"encoded bearer", "Bearer%20tok", "Bearer%20" + RedactedSecret},
		{"encoded bearer in query", "https://example.com?h=bearer%20tok&x=1", "https://example.com?h=bearer%20" + RedactedSecret + "&x=1"},
		{"authorization param", "authorization=tok", "authorization=" + RedactedSecret},
		{"authorization oauth encoded", "authorization=OAuth%20tok", "authorization=OAuth%20" + RedactedSecret},
		{"authorization oauth space", "authorization=OAuth tok", "authorization=OAuth " + RedactedSecret},
		{"authorization bearer encoded", "authorization=Bearer%20tok", "authorization=Bearer%20" + RedactedSecret},
		{"authorization bearer space", "authorization=Bearer tok", "authorization=Bearer " + RedactedSecret},
		{"authorization in query", "https://example.com/cb?authorization=OAuth%20tok&ok=1", "https://example.com/cb?authorization=OAuth%20" + RedactedSecret + "&ok=1"},
		{"authorization quoted value", `authorization="OAuth tok"`, `authorization="OAuth ` + RedactedSecret + `"`},
		{"prose authorization failed", "OAuth authorization failed", "OAuth authorization failed"},
		{"prose authorization colon", "authorization: user denied", "authorization: user denied"},
		{"prose authorization required", "authorization required", "authorization required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewRedactor().Redact(tc.input); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestContainsCredentialMarkerIncludesDeviceCode(t *testing.T) {
	if !ContainsCredentialMarker("device_code", MarkerLoose) {
		t.Error("ContainsCredentialMarker(\"device_code\", MarkerLoose) = false, want true")
	}
	if ContainsCredentialMarker("device_code", MarkerStrict) {
		t.Error("ContainsCredentialMarker(\"device_code\", MarkerStrict) = true, want false")
	}
	if !ContainsCredentialMarker("device_code=tok", MarkerStrict) {
		t.Error("ContainsCredentialMarker(\"device_code=tok\", MarkerStrict) = false, want true")
	}
	if !ContainsCredentialMarker("device-code=tok", MarkerStrict) {
		t.Error("ContainsCredentialMarker(\"device-code=tok\", MarkerStrict) = false, want true")
	}
}

func TestContainsCredentialMarkerAuthorizationOAuthAndEscSplit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		mode  MarkerMode
		want  bool
	}{
		{"strict authorization oauth", "Authorization: OAuth tok", MarkerStrict, true},
		{"strict authorization oauth lowercase", "authorization: oauth tok", MarkerStrict, true},
		{"strict esc-split authorization oauth", "Authorization:\x1b OAuth tok", MarkerStrict, true},
		{"strict esc-split oauth scheme", "oa\x1buth:tok", MarkerStrict, true},
		{"strict esc-split key", "code-\x1bverifier=abc", MarkerStrict, true},
		{"loose esc-split key", "device\x1b_code", MarkerLoose, true},
		{"strict plain prose authorization", "authorization failed", MarkerStrict, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContainsCredentialMarker(tc.input, tc.mode); got != tc.want {
				t.Errorf("ContainsCredentialMarker(%q, %v) = %v, want %v", tc.input, tc.mode, got, tc.want)
			}
		})
	}
}

func TestRedactorRedactsHyphenCredentialKeysAndEscSplitMarkers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{"code-verifier", "code-verifier=abc", "code-verifier=" + RedactedSecret},
		{"code-challenge", "code-challenge=xyz", "code-challenge=" + RedactedSecret},
		{"authorization-code", "authorization-code=secret123", "authorization-code=" + RedactedSecret},
		{"device-code", "device-code=dev456", "device-code=" + RedactedSecret},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewRedactor().Redact(tc.input); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}

	got := NewRedactor().RedactDisplay("code-\x1bverifier=abc Authorization:\x1b OAuth tok123")
	if strings.Contains(got, "abc") || strings.Contains(got, "tok123") || strings.Contains(got, "\x1b") {
		t.Fatalf("RedactDisplay = %q, want ESC-split markers redacted without controls", got)
	}
}

func TestRedactorRedactsEmbeddedURLUserinfo(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{"https", "open https://user:secretpass@example.com/path", "open https://%3Credacted%3E@example.com/path"},
		{"ws", "dial ws://user:secretpass@irc-ws.example:80/ws", "dial ws://%3Credacted%3E@irc-ws.example:80/ws"},
		{"wss", "dial wss://user:secretpass@eventsub.example/ws", "dial wss://%3Credacted%3E@eventsub.example/ws"},
		{"irc", "dial irc://user:secretpass@irc.chat.twitch.tv:6667", "dial irc://%3Credacted%3E@irc.chat.twitch.tv:6667"},
		{"ircs punctuation", "dial (ircs://user:secretpass@irc.example:6697).", "dial (ircs://%3Credacted%3E@irc.example:6697)."},
		{"ipv6 bare", "connect https://alice:supersecret@[::1]", "connect https://%3Credacted%3E@[::1]"},
		{"ipv6 bracketed", "[https://alice:supersecret@[::1]]", "[https://%3Credacted%3E@[::1]]"},
		{"ipv6 punctuated", "(https://alice:supersecret@[::1]).", "(https://%3Credacted%3E@[::1])."},
		{"ipv6 bang", "connect https://alice:supersecret@[::1]!", "connect https://%3Credacted%3E@[::1]!"},
		{"ipv6 port and path", "connect https://alice:supersecret@[::1]:8080/path", "connect https://%3Credacted%3E@[::1]:8080/path"},
		{"userinfo and query", "https://user:secretpass@example.com/cb?access_token=tok123", "https://%3Credacted%3E@example.com/cb?access_token=" + RedactedSecret},
		{"clean url", "https://example.com/path", "https://example.com/path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewRedactor().Redact(tc.input); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
	got := NewRedactor().WithPlaceholder("[redacted]").Redact("https://user:secretpass@example.com/path")
	if strings.Contains(got, "secretpass") || !strings.Contains(got, "%5Bredacted%5D@") {
		t.Fatalf("Redact with placeholder = %q, want encoded custom placeholder", got)
	}
}

func TestRedactorRedactsAuthorizationBasicHeader(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"header", "Authorization: Basic dXNlcjpwYXNz==", "Authorization: Basic " + RedactedSecret},
		{"lower case", "authorization: basic dXNlcjpwYXNz", "authorization: basic " + RedactedSecret},
		{"no space after colon", "Authorization:Basic dXNlcjpwYXNz", "Authorization:Basic " + RedactedSecret},
		{"json", `{"Authorization":"Basic dXNlcjpwYXNz"}`, `{"Authorization":"Basic ` + RedactedSecret + `"}`},
		{"spaced json", `{"Authorization": "Basic dXNlcjpwYXNz"}`, `{"Authorization": "Basic ` + RedactedSecret + `"}`},
		{"param", "authorization=Basic%20dXNlcjpwYXNz", "authorization=Basic%20" + RedactedSecret},
		{"prose", "Basic authentication failed", "Basic authentication failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NewRedactor().Redact(tc.input); got != tc.want {
				t.Errorf("Redact(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}
