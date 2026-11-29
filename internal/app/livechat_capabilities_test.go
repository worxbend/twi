package app

import "github.com/worxbend/twi/internal/livechat"

// The shell discovers these optional capabilities by assertion, so a renamed
// method would switch them off silently. livechat must not import app, so
// the compile-time checks live here.
var (
	_ MalformedNotificationCounter = (*livechat.ServiceSource)(nil)
	_ ModerationSource             = (*livechat.HistorySource)(nil)
)
