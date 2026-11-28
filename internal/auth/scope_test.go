package auth

import (
	"reflect"
	"testing"
)

func TestRequiredChatScopesAndMissingScopes(t *testing.T) {
	required := RequiredChatScopes()
	if !reflect.DeepEqual(required, []Scope{ScopeChatRead, ScopeChatEdit}) {
		t.Fatalf("required chat scopes = %#v, want read/edit", required)
	}

	required[0] = "mutated"
	if got := RequiredChatScopes()[0]; got != ScopeChatRead {
		t.Fatalf("RequiredChatScopes allowed mutation, first scope = %q", got)
	}

	if missing := MissingScopes([]Scope{ScopeChatEdit}, RequiredChatScopes()); !reflect.DeepEqual(missing, []Scope{ScopeChatRead}) {
		t.Fatalf("missing = %#v, want chat:read", missing)
	}
}

// moderationWireScopes is the channel.moderate v2 grant set, in request order.
var moderationWireScopes = []string{
	"moderator:read:blocked_terms", "moderator:read:chat_settings", "moderator:read:unban_requests", "moderator:read:banned_users",
	"moderator:read:chat_messages", "moderator:read:warnings", "moderator:read:moderators", "moderator:read:vips",
}

// TestCapabilityScopesWireValues pins the exact OAuth scope strings, and
// their order, that each login capability requests.
func TestCapabilityScopesWireValues(t *testing.T) {
	t.Parallel()
	loginWire := []string{"chat:read", "chat:edit", "channel:manage:broadcast", "moderator:read:followers", "channel:read:subscriptions", "clips:edit", "user:read:follows"}
	tests := []struct {
		capabilities []string
		want         []string
	}{
		{[]string{"", "tui"}, loginWire},
		{[]string{"read", "chat-read"}, []string{"chat:read"}},
		{[]string{"send", "chat-send"}, []string{"user:write:chat"}},
		{[]string{"bot-send"}, []string{"user:write:chat", "user:bot"}},
		{[]string{"channel-bot"}, []string{"channel:bot"}},
		{[]string{"moderation-read"}, append([]string{"user:read:chat", "user:read:moderated_channels"}, moderationWireScopes...)},
		{[]string{"validation"}, append([]string{"chat:read", "chat:edit", "user:read:chat", "user:write:chat", "moderator:manage:chat_messages", "user:read:moderated_channels", "user:bot", "channel:bot"}, moderationWireScopes...)},
		{[]string{"eventsub", "eventsub-read"}, []string{"user:read:chat"}},
	}
	for _, tt := range tests {
		for _, capability := range tt.capabilities {
			t.Run("capability="+capability, func(t *testing.T) {
				t.Parallel()
				scopes, ok := CapabilityScopes(capability)
				if got := ScopeValues(scopes); !ok || !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("CapabilityScopes(%q) = %q, %v; want %q, true", capability, got, ok, tt.want)
				}
			})
		}
	}
	if scopes, ok := CapabilityScopes("unknown"); ok || scopes != nil {
		t.Fatalf("CapabilityScopes(unknown) = %q, %v; want nil, false", scopes, ok)
	}
	if got := ScopeValues(LoginScopes()); !reflect.DeepEqual(got, loginWire) {
		t.Fatalf("LoginScopes = %q, want %q", got, loginWire)
	}
	if got := ScopeValues(ModerationScopes()); !reflect.DeepEqual(got, moderationWireScopes) {
		t.Fatalf("ModerationScopes = %q, want %q", got, moderationWireScopes)
	}
}

func TestScopesConvertsNonEmptyStrings(t *testing.T) {
	got := Scopes(" chat:read ", "", "chat:edit")
	if !reflect.DeepEqual(got, []Scope{ScopeChatRead, ScopeChatEdit}) {
		t.Fatalf("Scopes = %#v, want read/edit", got)
	}
	if values := ScopeValues(got); !reflect.DeepEqual(values, []string{"chat:read", "chat:edit"}) {
		t.Fatalf("ScopeValues = %#v, want string values", values)
	}
}
