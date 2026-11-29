package app_test

import (
	"github.com/worxbend/twi/internal/app"
	"github.com/worxbend/twi/internal/history"
)

// The history attachment is the production recorder. history must not import
// app, so the compile-time check lives here (SHELL-005, DATA-036).
var _ app.ChatRecorder = (*history.Attachment)(nil)
