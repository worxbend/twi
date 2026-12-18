package app

import "github.com/worxbend/twi/internal/livechat"

// The shell discovers these optional capabilities by assertion, so a renamed
// method would switch them off silently. livechat must not import app, so
// the compile-time checks live here: one line per capability each source
// implements.
var (
	_ ChannelJoiner          = (*livechat.IRCSource)(nil)
	_ MembershipSource       = (*livechat.IRCSource)(nil)
	_ MessageDropCounter     = (*livechat.IRCSource)(nil)
	_ ModerationSource       = (*livechat.IRCSource)(nil)
	_ UserStateSource        = (*livechat.IRCSource)(nil)
	_ reconnectingChatClient = (*livechat.IRCSource)(nil)

	_ MalformedNotificationCounter = (*livechat.ServiceSource)(nil)
	_ MembershipSource             = (*livechat.ServiceSource)(nil)
	_ MessageDropCounter           = (*livechat.ServiceSource)(nil)
	_ ModerationSource             = (*livechat.ServiceSource)(nil)
	_ UserStateSource              = (*livechat.ServiceSource)(nil)
	_ reconnectingChatClient       = (*livechat.ServiceSource)(nil)

	_ ModerationSource = (*livechat.HistorySource)(nil)
)
