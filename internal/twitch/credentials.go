package twitch

import "strings"

// NormalizeIRCOAuthToken puts a token into the form Twitch IRC requires.
//
// Twitch's IRC login expects the access token prefixed with "oauth:", while
// every other place a token appears -- Helix headers, the OAuth endpoints,
// what a user pastes from the Twitch developer console -- uses it bare. The
// rule lives here because three packages need it and had a copy each: the
// config loader, the CLI, and the IRC transport writing the token to the wire
// after a refresh. Three copies of a rule about credentials is three chances
// for them to disagree about what gets sent.
//
// A blank token is returned unchanged: "oauth:" on its own is not a credential
// and would only turn a missing-token error into a rejected-login one.
func NormalizeIRCOAuthToken(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(strings.ToLower(value), "oauth:") {
		return value
	}
	return "oauth:" + value
}

// BareAccessToken strips the "oauth:" prefix (any case) an IRC-style token
// carries, since Helix and EventSub want the bare access token. It is the
// inverse of NormalizeIRCOAuthToken; both adapters share it so they cannot
// disagree about which token reaches the wire.
func BareAccessToken(value string) string {
	value = strings.TrimSpace(value)
	if prefix, body, ok := strings.Cut(value, ":"); ok && strings.EqualFold(prefix, "oauth") {
		return strings.TrimSpace(body)
	}
	return value
}
