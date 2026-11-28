package helix

// helixBaseURL is the root of every Twitch Helix endpoint. Each adapter's
// default URL below derives from it; a config's Endpoint field overrides one.
const helixBaseURL = "https://api.twitch.tv/helix"

const (
	defaultHelixAuthorizationURL         = helixBaseURL + "/authorization/users"
	defaultHelixChannelBadgesURL         = helixBaseURL + "/chat/badges"
	defaultHelixChannelEmotesURL         = helixBaseURL + "/chat/emotes"
	defaultHelixChannelFollowersURL      = helixBaseURL + "/channels/followers"
	defaultHelixChannelsURL              = helixBaseURL + "/channels"
	defaultHelixChatMessagesURL          = helixBaseURL + "/chat/messages"
	defaultHelixClipsURL                 = helixBaseURL + "/clips"
	defaultHelixEventSubSubscriptionsURL = helixBaseURL + "/eventsub/subscriptions"
	defaultHelixFollowedChannelsURL      = helixBaseURL + "/channels/followed"
	defaultHelixGlobalBadgesURL          = helixBaseURL + "/chat/badges/global"
	defaultHelixGlobalEmotesURL          = helixBaseURL + "/chat/emotes/global"
	defaultHelixModeratedChannelsURL     = helixBaseURL + "/moderation/channels"
	defaultHelixSearchCategoriesURL      = helixBaseURL + "/search/categories"
	defaultHelixStreamMarkersURL         = helixBaseURL + "/streams/markers"
	defaultHelixStreamsURL               = helixBaseURL + "/streams"
	defaultHelixSubscriptionsURL         = helixBaseURL + "/subscriptions"
	defaultHelixUsersURL                 = helixBaseURL + "/users"
)
