package eventsub

import (
	"net/url"
	"testing"

	"github.com/worxbend/twi/internal/twitch/adaptertest"
)

// fuzzEventSeeds pairs each subscription type normalize handles with an event
// payload carrying the hostile text in its display fields.
var fuzzEventSeeds = []struct{ subscription, event string }{
	{"channel.chat.message", `{"broadcaster_user_id":"1","broadcaster_user_login":"alpha","chatter_user_id":"2",` +
		`"chatter_user_login":"viewer\u001b[2J","chatter_user_name":"Viewer\u202e","message_id":"m1","message_type":"text",` +
		`"message":{"text":"hi\u009bthere","fragments":[{"type":"text","text":"hi\u001b[2J"},{"type":"emote","text":"Kappa",` +
		`"emote":{"id":"25"}},{"type":"mention","text":"@alpha","mention":{"user_id":"1"}}]},` +
		`"badges":[{"set_id":"subscriber\u001b","id":"12","info":"\u202e"}],"cheer":{"bits":100},` +
		`"reply":{"parent_message_id":"p","parent_user_id":"3","parent_user_login":"parent\u001b","parent_user_name":"P","parent_message_body":"\u202e"}}`},
	{"channel.chat.message", `{"message":{"text":"\u0001ACTION waves\u001b\u0001"},"color":"#fff"}`},
	{"channel.chat.notification", `{"broadcaster_user_login":"alpha","chatter_user_login":"viewer","message_id":"n1",` +
		`"notice_type":"sub_gift","system_message":"gift\u001b[2J","message":{"text":"\u202e"},` +
		`"sub_gift":{"recipient_user_id":"4","recipient_user_login":"recipient\u001b","sub_tier":"1000\u001b"}}`},
	{"channel.chat.notification", `{"notice_type":"raid","raid":{"user_id":"5","user_login":"raider\u001b","viewer_count":3}}`},
	{"channel.moderate", `{"broadcaster_user_login":"alpha","moderator_user_login":"mod\u001b","moderator_user_name":"Mod",` +
		`"action":"ban","ban":{"user_id":"3","user_login":"target\u001b","user_name":"T","reason":"spam\u202e"}}`},
	{"channel.moderate", `{"action":"warn","warn":{"user_login":"t","reason":"\u001b","chat_rules_cited":["\u202e"]}}`},
	{"channel.moderate", `{"action":"add_blocked_term","automod_terms":{"action":"add","list":"blocked","terms":["\u001b[2J"]}}`},
	{"channel.moderate", `{"action":"custom\u001b"}`},
	{"channel.chat.user_message_hold", `{"broadcaster_user_login":"alpha","user_id":"2","message_id":"held"}`},
	{"channel.chat.user_message_update", `{"broadcaster_user_login":"alpha","user_id":"2","message_id":"held","status":"denied\u001b"}`},
	{"channel.chat.message_delete", `{"broadcaster_user_login":"alpha","target_user_id":"2","message_id":"del"}`},
	{"channel.chat.clear_user_messages", `{"broadcaster_user_login":"alpha","target_user_id":"2","target_user_login":"t\u001b"}`},
	{"channel.chat.clear", `{"broadcaster_user_login":"alpha"}`},
	{"channel.unknown", `{}`},
	{"channel.chat.message", `[`},
}

// FuzzNormalizeIsDisplaySafe feeds normalize an arbitrary subscription type
// and event payload. It must not panic, and every display field of the event
// it returns must be display-safe (ADR 0012); identifiers are exempt.
func FuzzNormalizeIsDisplaySafe(f *testing.F) {
	for _, seed := range fuzzEventSeeds {
		f.Add(seed.subscription, []byte(seed.event))
	}
	f.Fuzz(func(t *testing.T, subscription string, event []byte) {
		normalized, err := normalize(controlFrame(subscription, string(event)))
		if err != nil {
			return
		}
		adaptertest.AssertDisplaySafe(t, normalized, adaptertest.IdentifierPaths...)
	})
}

// FuzzValidateReconnectURL holds the session_reconnect check to its promise:
// an accepted URL keeps the configured scheme and host and carries no
// userinfo or fragment, also once the client turns it back into the string it
// dials.
func FuzzValidateReconnectURL(f *testing.F) {
	const base = "wss://eventsub.wss.twitch.tv/ws"
	for _, seed := range []string{
		base, base + "?id=reconnect", "wss://eventsub.wss.twitch.tv:443/ws", "ws://eventsub.wss.twitch.tv/ws",
		"wss://evil.example/ws", "wss://user:pass@eventsub.wss.twitch.tv/ws", base + "#fragment",
		"wss://eventsub.wss.twitch.tv@evil.example/ws", "wss://eventsub.wss.twitch.tv%2Eevil.example/ws",
		"//eventsub.wss.twitch.tv/ws", "WSS://eventsub.wss.twitch.tv/ws", "wss://eventsub.wss.twitch.tv\\@evil.example/",
		"wss://eventsub.wss.twitch.tv/%2e%2e/", "wss://[::1]/ws", "",
	} {
		f.Add(seed)
	}
	configured, err := url.Parse(base)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		endpoint, err := validateReconnectURL(raw, base)
		if err != nil {
			if endpoint != nil {
				t.Fatalf("validateReconnectURL(%q) = %v and error %v", raw, endpoint, err)
			}
			return
		}
		dialed, err := url.Parse(endpoint.String())
		if err != nil {
			t.Fatalf("accepted %q, but its string %q does not parse: %v", raw, endpoint, err)
		}
		for _, u := range []*url.URL{endpoint, dialed} {
			if u.Scheme != configured.Scheme || u.Host != configured.Host || u.User != nil || u.Fragment != "" {
				t.Fatalf("accepted %q as %q: scheme %q, host %q, userinfo %v, fragment %q",
					raw, u, u.Scheme, u.Host, u.User, u.Fragment)
			}
		}
	})
}
