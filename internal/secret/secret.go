// Package secret holds the credential-safety kernel: Secret, a string that
// redacts itself whenever it is formatted or encoded, and Redactor, which
// removes known secrets and OAuth credential patterns from text bound for a
// terminal, a log or an error message.
//
// It lives apart from auth so packages that only need redaction, such as
// debuglog and storage, do not depend on the OAuth client (ARCH-023).
package secret

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/worxbend/twi/internal/textsafe"
)

const (
	// RedactedSecret is the placeholder used when a sensitive auth value is
	// formatted or redacted for user-facing output.
	RedactedSecret = "<redacted>"
)

var (
	// oauthQuotedTokenPattern catches oauth:"abc", which the unquoted pattern
	// below deliberately cannot: it stops at a quote so that a token embedded
	// in JSON does not swallow its own closing delimiter. Twitch's IRC errors
	// quote the token this way, so without this the value survives redaction.
	// It runs first, because once the quotes are gone the bare pattern would
	// have nothing left to anchor on. The two quote styles are spelled out
	// separately because Go's regexp engine has no backreferences.
	oauthQuotedTokenPattern = regexp.MustCompile(`(?i)oauth:("[^"]*"|'[^']*')`)
	oauthTokenPattern       = regexp.MustCompile(`(?i)oauth:[^\s"'&?]+`)
	bearerTokenPattern      = regexp.MustCompile(`(?i)(bearer(?:\s+|%20))[^\s"'&?]+`)
	credentialKeyPattern    = regexp.MustCompile(`(?i)(?P<key>` + keyAlternation(withHyphenSpellings(credentialKeys)) + `)(?P<sep>["']?\s*[:=]\s*["']?)(?P<value>[^"'\s&?]+)`)
	credentialKeyIndex      = 2 * credentialKeyPattern.SubexpIndex("key")
	credentialSepIndex      = 2 * credentialKeyPattern.SubexpIndex("sep")
	credentialValueIndex    = 2 * credentialKeyPattern.SubexpIndex("value")

	// oauthHeaderPattern catches the token in Twitch's "Authorization: OAuth
	// <token>" header, also as a quoted JSON pair. It is anchored on the
	// header name on purpose: a bare "OAuth \S+" would also eat the next word
	// of prose such as "OAuth token invalid", which runtimeauth writes and
	// which is worth keeping readable.
	oauthHeaderPattern = regexp.MustCompile(`(?i)(authorization["']?\s*:\s*["']?oauth\s+)[^\s"'&?]+`)

	// basicHeaderPattern catches HTTP Basic credentials in an "Authorization:
	// Basic <token>" header, also as a quoted JSON pair.
	basicHeaderPattern = regexp.MustCompile(`(?i)(authorization["']?\s*:\s*["']?basic\s+)[^\s"'&?]+`)

	// rawURLPattern finds URLs whose userinfo component may carry embedded
	// credentials across HTTP, WebSocket, and IRC schemes.
	rawURLPattern = regexp.MustCompile(`(?i)\b(?:https?|wss?|ircs?)://[^\s"'<>]+`)

	// authorizationParamPattern catches credentials passed in an
	// authorization=... query or form pair, with an optional OAuth, Bearer, or
	// Basic prefix separated by whitespace or %20. Requiring "=" leaves plain
	// prose mentioning authorization untouched.
	authorizationParamPattern = regexp.MustCompile(`(?i)(authorization["']?\s*=\s*["']?(?:(?:oauth|bearer|basic)(?:\s+|%20))?)[^\s"'&?]+`)
)

// Secret wraps a sensitive auth value. Its default string formatting is
// redacted; callers must use Reveal when they intentionally need the raw value
// for an OAuth HTTP request, token validation request, or test assertion.
type Secret string

// NewSecret returns a Secret containing value.
func NewSecret(value string) Secret {
	return Secret(value)
}

// Present reports whether the secret contains a non-empty value after trimming
// surrounding whitespace.
func (s Secret) Present() bool {
	return strings.TrimSpace(s.Reveal()) != ""
}

// Reveal returns the raw secret value. Do not include this value in logs,
// formatted errors, diagnostics, snapshots, or persisted records before the
// credential storage boundary explicitly owns that behavior.
func (s Secret) Reveal() string {
	return string(s)
}

// Redacted returns the printable representation for this secret.
func (s Secret) Redacted() string {
	if !s.Present() {
		return ""
	}
	return RedactedSecret
}

// String returns a redacted representation of the secret.
func (s Secret) String() string {
	return s.Redacted()
}

// GoString returns a redacted representation used by %#v formatting.
func (s Secret) GoString() string {
	if !s.Present() {
		return `secret.Secret("")`
	}
	return "secret.Secret(" + RedactedSecret + ")"
}

// MarshalJSON encodes the redacted representation so accidental structured
// output does not persist raw secrets.
func (s Secret) MarshalJSON() ([]byte, error) {
	return []byte(strconv.Quote(s.Redacted())), nil
}

// MarshalText encodes the redacted representation for text encoders.
func (s Secret) MarshalText() ([]byte, error) {
	return []byte(s.Redacted()), nil
}

// Redactor redacts auth secrets and common OAuth credential patterns from text
// that may become user-facing output.
type Redactor struct {
	secrets []string
	// placeholder replaces a redacted value. Empty means RedactedSecret.
	//
	// It exists so a surface that already prints a different marker can adopt
	// this redactor without changing its output. The alternative -- letting
	// that surface keep its own copy of the patterns to keep its own marker --
	// is what allowed them to drift apart in the first place.
	placeholder string
}

// WithPlaceholder returns a copy of r that writes marker in place of a
// redacted value.
func (r Redactor) WithPlaceholder(marker string) Redactor {
	r.placeholder = marker
	return r
}

// marker is the placeholder this redactor writes.
func (r Redactor) marker() string {
	if r.placeholder == "" {
		return RedactedSecret
	}
	return r.placeholder
}

// NewRedactor creates a redactor for explicit secret values. OAuth-prefixed
// access tokens are redacted both with and without the oauth: prefix.
func NewRedactor(secrets ...Secret) Redactor {
	return Redactor{secrets: secretStrings(secrets)}
}

// With returns a copy of r that also redacts secrets.
//
// A multi-step flow learns its secrets as it goes: an OAuth login knows the
// configured credentials up front, then the authorization URL and state, then
// the callback code, then the tokens. Every step has to redact everything
// learned so far, and extending the redactor says that directly. Building a
// fresh redactor at each step instead means restating the earlier secrets
// every time, which is where one eventually gets left out.
func (r Redactor) With(secrets ...Secret) Redactor {
	if len(secrets) == 0 {
		return r
	}
	r.secrets = mergeSecretStrings(r.secrets, secrets)
	return r
}

// Redact removes known OAuth credential patterns and the explicit secrets
// configured on the redactor.
func (r Redactor) Redact(value string) string {
	if value == "" {
		return ""
	}

	marker := r.marker()
	for _, secret := range r.secrets {
		value = strings.ReplaceAll(value, secret, marker)
	}
	value = redactURLsInText(value, marker)
	value = oauthQuotedTokenPattern.ReplaceAllString(value, marker)
	value = oauthTokenPattern.ReplaceAllString(value, marker)
	value = bearerTokenPattern.ReplaceAllString(value, "${1}"+marker)
	value = oauthHeaderPattern.ReplaceAllString(value, "${1}"+marker)
	value = basicHeaderPattern.ReplaceAllString(value, "${1}"+marker)
	value = authorizationParamPattern.ReplaceAllString(value, "${1}"+marker)
	return redactCredentialKeys(value, marker)
}

func redactURLsInText(value, marker string) string {
	return rawURLPattern.ReplaceAllStringFunc(value, func(token string) string {
		return redactURLToken(token, marker)
	})
}

func redactURLToken(value, marker string) string {
	trimmed, suffix := trimURLSuffix(value)
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil || !parsed.IsAbs() || parsed.User == nil {
		return value
	}
	clone := *parsed
	clone.User = url.User(marker)
	return clone.String() + suffix
}

// trimURLSuffix splits trailing prose punctuation and unbalanced closing
// delimiters off a URL token while preserving balanced brackets such as IPv6
// literal hosts (e.g. https://user:pass@[::1]).
func trimURLSuffix(value string) (trimmed, suffix string) {
	end := len(value)
	for end > 0 {
		switch value[end-1] {
		case '.', ',', ';', ':', '!', '?':
			end--
		case ')':
			if strings.Count(value[:end], ")") <= strings.Count(value[:end], "(") {
				return value[:end], value[end:]
			}
			end--
		case ']':
			if strings.Count(value[:end], "]") <= strings.Count(value[:end], "[") {
				return value[:end], value[end:]
			}
			end--
		case '}':
			if strings.Count(value[:end], "}") <= strings.Count(value[:end], "{") {
				return value[:end], value[end:]
			}
			end--
		default:
			return value[:end], value[end:]
		}
	}
	return "", value
}

// RedactDisplay makes text that may hold remote input safe to print on a
// terminal: it removes terminal controls, then redacts. Controls go first so
// that an escape byte inside a secret cannot hide it from the redactor and
// then vanish, leaving the secret whole on screen.
func (r Redactor) RedactDisplay(value string) string {
	return r.Redact(textsafe.Display(value))
}

// redactCredentialKeys replaces the value after each credential key, except
// where the key is a word in a sentence (see isProseMention).
func redactCredentialKeys(text, marker string) string {
	var out strings.Builder
	start := 0
	for start < len(text) {
		match := credentialKeyPattern.FindStringSubmatchIndex(text[start:])
		if match == nil {
			if start == 0 {
				return text // the common case: nothing to copy
			}
			break
		}
		for i := range match {
			match[i] += start
		}
		valueStart, valueEnd := match[credentialValueIndex], match[credentialValueIndex+1]
		out.WriteString(text[start:valueStart])
		start = valueStart
		if isProseMention(text, match) {
			// Resume at the value, not past it: "code: code=x" still holds a
			// credential after the prose.
			continue
		}
		out.WriteString(marker)
		start = valueEnd
	}
	out.WriteString(text[start:])
	return out.String()
}

// isProseMention reports whether a credential-key match is English rather
// than a key/value pair, as in "exchange Twitch OAuth code: Twitch returned
// HTTP 400".
//
// Only "code" and "state" are words as well as keys, and only one spelling
// is ambiguous: the bare word, then a colon and a space, then a plain word.
// Every other form stays a credential: "=" or a quote around the key or the
// separator, no space after the colon, a compound key ("device_code"), or a
// value holding a digit or punctuation, as real codes and states do. A
// letters-only secret written as "code: value" is left to the explicit
// secrets the login flow registers.
func isProseMention(text string, match []int) bool {
	keyStart, keyEnd := match[credentialKeyIndex], match[credentialKeyIndex+1]
	if !isWordKey(strings.ToLower(text[keyStart:keyEnd])) {
		return false
	}
	if keyStart > 0 && (isKeyByte(text[keyStart-1]) || isQuote(text[keyStart-1])) {
		return false
	}
	sep := text[match[credentialSepIndex]:match[credentialSepIndex+1]]
	if strings.ContainsAny(sep, `"'=`) || strings.TrimRightFunc(sep, unicode.IsSpace) == sep {
		return false
	}
	return isLetters(text[match[credentialValueIndex]:match[credentialValueIndex+1]])
}

// isKeyByte reports whether b can continue a key name, so that "code" after
// it is the tail of a longer key such as device_code.
func isKeyByte(b byte) bool {
	return isLetter(b) || ('0' <= b && b <= '9') || b == '_' || b == '-'
}

func isQuote(b byte) bool {
	return b == '"' || b == '\''
}

func isLetters(value string) bool {
	for i := 0; i < len(value); i++ {
		if !isLetter(value[i]) {
			return false
		}
	}
	return value != ""
}

func isLetter(b byte) bool {
	return ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z')
}

// keyAlternation joins keys into a regexp alternation, in list order.
func keyAlternation(keys []string) string {
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = regexp.QuoteMeta(key)
	}
	return strings.Join(quoted, "|")
}

func secretStrings(secrets []Secret) []string {
	return mergeSecretStrings(nil, secrets)
}

// mergeSecretStrings folds secrets into the already-known strings, dropping
// blanks and duplicates, and returns them longest-first.
//
// The ordering matters: redaction is plain string replacement, so if one
// secret contains another (an "oauth:abc" token contains "abc"), replacing
// the shorter one first would leave the "oauth:" prefix and a redaction
// marker behind instead of removing the whole token.
func mergeSecretStrings(known []string, secrets []Secret) []string {
	seen := map[string]bool{}
	values := make([]string, 0, len(known)+len(secrets))
	for _, value := range known {
		appendSecretString(&values, seen, value)
	}
	for _, secret := range secrets {
		value := strings.TrimSpace(secret.Reveal())
		if value == "" {
			continue
		}
		appendSecretString(&values, seen, value)
		if prefix, body, ok := strings.Cut(value, ":"); ok && strings.EqualFold(prefix, "oauth") {
			appendSecretString(&values, seen, strings.TrimSpace(body))
		}
	}

	slices.SortStableFunc(values, func(a, b string) int {
		return cmp.Compare(len(b), len(a))
	})
	return values
}

func appendSecretString(values *[]string, seen map[string]bool, value string) {
	if value == "" || seen[value] {
		return
	}
	seen[value] = true
	*values = append(*values, value)
}
