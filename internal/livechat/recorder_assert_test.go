package livechat_test

import (
	"github.com/worxbend/twi/internal/history"
	"github.com/worxbend/twi/internal/livechat"
)

// The history attachment is the production recorder. history must not import
// livechat, so the compile-time check lives here (SHELL-005, DATA-036).
var _ livechat.Recorder = (*history.Attachment)(nil)
