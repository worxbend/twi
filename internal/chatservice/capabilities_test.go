package chatservice_test

import (
	"github.com/worxbend/twi/internal/chatservice"
	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/eventsub"
)

// The service discovers these optional capabilities by type assertion, so a
// renamed EventSub method would silently disable partial capture, terminal
// errors or loss accounting. Fail the build instead. The check lives in a
// test: production chatservice must not import adapters (ADR 0011).
var (
	_ chatservice.Reader                = (*eventsub.Client)(nil)
	_ chatservice.UnavailableReporter   = (*eventsub.Client)(nil)
	_ chatservice.TerminalErrorReporter = (*eventsub.Client)(nil)
	_ chatservice.MalformedReporter     = (*eventsub.Client)(nil)
	_ twitch.EventDropCounter           = (*eventsub.Client)(nil)
)
