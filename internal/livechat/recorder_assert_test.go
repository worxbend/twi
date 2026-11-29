package livechat_test

import (
	"github.com/worxbend/twi/internal/capture"
	"github.com/worxbend/twi/internal/livechat"
)

// capture.Recorder is the production recorder. capture must not import
// livechat, so the compile-time check lives here (SHELL-005, DATA-036).
var _ livechat.Recorder = (*capture.Recorder)(nil)
