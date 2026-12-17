package auth

import (
	"slices"
	"strings"
)

// Scope is a Twitch OAuth scope requested or granted during login.
type Scope string

const (
	// ScopeChatRead allows Twitch IRC clients to receive chat messages.
	ScopeChatRead      Scope = "chat:read"
	ScopeUserWriteChat Scope = "user:write:chat"
	ScopeUserReadChat  Scope = "user:read:chat"
	// ScopeChatEdit allows Twitch IRC clients to send chat messages.
	ScopeChatEdit Scope = "chat:edit"
	// ScopeChannelManageBroadcast allows reading and updating the
	// authenticated broadcaster's channel info (title, category, language,
	// tags) through Twitch Helix "Get/Modify Channel Information", and
	// creating/listing stream markers.
	ScopeChannelManageBroadcast Scope = "channel:manage:broadcast"
	// ScopeModeratorReadFollowers allows reading the authenticated
	// broadcaster's own follower list/count through Twitch Helix "Get
	// Channel Followers" (moderator_id set to the broadcaster's own ID).
	ScopeModeratorReadFollowers Scope = "moderator:read:followers"
	// ScopeChannelReadSubscriptions allows reading the authenticated
	// broadcaster's subscriber count through Twitch Helix "Get Broadcaster
	// Subscriptions".
	ScopeChannelReadSubscriptions Scope = "channel:read:subscriptions"
	// ScopeClipsEdit allows creating a clip of the authenticated
	// broadcaster's active stream through Twitch Helix "Create Clip", used
	// by the /clip chat command.
	ScopeClipsEdit Scope = "clips:edit"
	// ScopeUserReadFollows allows reading the channels the authenticated
	// user follows through Twitch Helix "Get Followed Channels", used to
	// autocomplete the /channels picker.
	ScopeUserReadFollows Scope = "user:read:follows"
	// ScopeUserBot lets an app act in chat as the authorizing user, shown
	// as a bot; app-token sends require it from the sender.
	ScopeUserBot Scope = "user:bot"
	// ScopeChannelBot lets the authorizing broadcaster admit an app's bot
	// users to their channel's chat.
	ScopeChannelBot Scope = "channel:bot"
	// ScopeUserReadModeratedChannels allows reading the channels the user
	// moderates, used as proof of a moderator role in a room.
	ScopeUserReadModeratedChannels Scope = "user:read:moderated_channels"
	// ScopeModeratorManageChatMessages allows deleting chat messages as a
	// moderator.
	ScopeModeratorManageChatMessages Scope = "moderator:manage:chat_messages"
)

// Read grants documented for the EventSub channel.moderate v2 subscription.
const (
	ScopeModeratorReadBlockedTerms  Scope = "moderator:read:blocked_terms"
	ScopeModeratorReadChatSettings  Scope = "moderator:read:chat_settings"
	ScopeModeratorReadUnbanRequests Scope = "moderator:read:unban_requests"
	ScopeModeratorReadBannedUsers   Scope = "moderator:read:banned_users"
	ScopeModeratorReadChatMessages  Scope = "moderator:read:chat_messages"
	ScopeModeratorReadWarnings      Scope = "moderator:read:warnings"
	ScopeModeratorReadModerators    Scope = "moderator:read:moderators"
	ScopeModeratorReadVIPs          Scope = "moderator:read:vips"
)

var requiredChatScopes = []Scope{ScopeChatRead, ScopeChatEdit}

var streamManageScopes = []Scope{ScopeChannelManageBroadcast}

var channelMetricsScopes = []Scope{ScopeModeratorReadFollowers, ScopeChannelReadSubscriptions}

var clipScopes = []Scope{ScopeClipsEdit}

var followedChannelScopes = []Scope{ScopeUserReadFollows}

// RequiredChatScopes returns the minimum OAuth scopes for twi's MVP chat read
// and send behavior.
func RequiredChatScopes() []Scope {
	return cloneScopes(requiredChatScopes)
}

// StreamManageScopes returns the OAuth scopes required to view and edit the
// broadcaster's own stream info (title, category, language, tags) on the
// Stream Info tab.
func StreamManageScopes() []Scope {
	return cloneScopes(streamManageScopes)
}

// ChannelMetricsScopes returns the OAuth scopes required to show follower
// and subscriber counts in the chat status line.
func ChannelMetricsScopes() []Scope {
	return cloneScopes(channelMetricsScopes)
}

// ClipScopes returns the OAuth scopes required for the /clip chat command.
func ClipScopes() []Scope {
	return cloneScopes(clipScopes)
}

// FollowedChannelScopes returns the OAuth scopes required to autocomplete
// the /channels picker from the channels the user follows.
func FollowedChannelScopes() []Scope {
	return cloneScopes(followedChannelScopes)
}

// LoginScopes returns every OAuth scope `twi login` requests: the required
// chat read/send scopes, stream info management for the Stream Info and
// Misc tabs, the channel metrics scopes for the status line's
// follower/subscriber counts, clip creation for the /clip command, and the
// follow list backing the /channels picker.
func LoginScopes() []Scope {
	scopes := RequiredChatScopes()
	scopes = append(scopes, StreamManageScopes()...)
	scopes = append(scopes, ChannelMetricsScopes()...)
	scopes = append(scopes, ClipScopes()...)
	scopes = append(scopes, FollowedChannelScopes()...)
	return scopes
}

// MissingScopes returns required scopes that are absent from granted.
func MissingScopes(granted, required []Scope) []Scope {
	have := make(map[Scope]bool, len(granted))
	for _, scope := range granted {
		have[scope] = true
	}

	missing := make([]Scope, 0, len(required))
	for _, scope := range required {
		if !have[scope] {
			missing = append(missing, scope)
		}
	}
	return missing
}

// Scopes converts non-empty string values into Scope values.
func Scopes(values ...string) []Scope {
	scopes := make([]Scope, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			scopes = append(scopes, Scope(value))
		}
	}
	return scopes
}

// ScopeValues converts scopes into their string OAuth values.
func ScopeValues(scopes []Scope) []string {
	values := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		values = append(values, string(scope))
	}
	return values
}

// cloneScopes copies scopes so callers never share a backing array. An empty
// list clones to nil, which keeps omitted and empty grants indistinguishable.
func cloneScopes(scopes []Scope) []Scope {
	if len(scopes) == 0 {
		return nil
	}
	return slices.Clone(scopes)
}

// CapabilityScopes maps an explicit login capability to its minimal scope set.
func CapabilityScopes(capability string) ([]Scope, bool) {
	switch capability {
	case "", "tui":
		return LoginScopes(), true
	case "read", "chat-read":
		return []Scope{ScopeChatRead}, true
	case "send", "chat-send":
		return []Scope{ScopeUserWriteChat}, true
	case "bot-send":
		return []Scope{ScopeUserWriteChat, ScopeUserBot}, true
	case "channel-bot":
		return []Scope{ScopeChannelBot}, true
	case "moderation-read":
		return slices.Concat([]Scope{ScopeUserReadChat, ScopeUserReadModeratedChannels}, ModerationScopes()), true
	case "validation":
		return slices.Concat([]Scope{ScopeChatRead, ScopeChatEdit, ScopeUserReadChat, ScopeUserWriteChat, ScopeModeratorManageChatMessages, ScopeUserReadModeratedChannels, ScopeUserBot, ScopeChannelBot}, ModerationScopes()), true
	case "eventsub", "eventsub-read":
		return []Scope{ScopeUserReadChat}, true
	default:
		return nil, false
	}
}

// ModerationScopes returns the documented minimal grants for channel.moderate v2.
func ModerationScopes() []Scope {
	return []Scope{
		ScopeModeratorReadBlockedTerms, ScopeModeratorReadChatSettings, ScopeModeratorReadUnbanRequests, ScopeModeratorReadBannedUsers,
		ScopeModeratorReadChatMessages, ScopeModeratorReadWarnings, ScopeModeratorReadModerators, ScopeModeratorReadVIPs,
	}
}
