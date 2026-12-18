package chatservice

import (
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/twitch"
	"github.com/worxbend/twi/internal/twitch/twitchtest"
)

// RUN-6: the TUI sets MaxReconnects to math.MaxInt and rides out an outage
// of any length; headless readers keep the default budget of five attempts,
// which an outage of about 8 s uses up. Either way an authentication failure
// or a terminal reader error ends the run at once. These pins run on
// synctest's fake clock, so minutes of capped backoff pass at once.

// interactive is the TUI's reconnect budget.
const interactive = math.MaxInt

// refusedDials maps the Factory calls first through last to their own
// error, so a scenario can tell which dial an exhausted run ended on.
func refusedDials(first, last int) (map[int]error, []error) {
	dials := map[int]error{}
	errs := make([]error, last+1)
	for i := first; i <= last; i++ {
		errs[i] = fmt.Errorf("dial %d refused", i)
		dials[i] = errs[i]
	}
	return dials, errs
}

func TestReconnectBudgets(t *testing.T) {
	testRunScenarios(t, reconnectScenarios)
}

var (
	outageDials, _                  = refusedDials(1, 20)
	headlessDials, headlessDialErrs = refusedDials(1, 20)
)

// reconnectScenarios pin the interactive and the default budgets.
var reconnectScenarios = []runScenario{
	{
		// 20 refused dials take 3.4 to 4.3 minutes of backoff capped at
		// 16 s, so within the 5 minutes the next dial is ready again,
		// behind one gap. A higher cap would not get there.
		name:      "an interactive run outlasts a long outage",
		config:    Config{Channels: twitchtest.MustChannels("alpha"), MaxReconnects: interactive},
		readers:   2,
		failDials: outageDials,
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepSend(1, upRoomState("alpha")),
			stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)), stepAdvance(5 * time.Minute),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected"}, pinReady),
			Readers: []string{"reader0", "nil", "reader1"}, Closed: []int{0}},
	},
	{
		// Each dial has its own error, and the run's wraps the fifth: no
		// sixth dial was made.
		name:      "the default budget ends the run on the fifth refused reconnect",
		config:    Config{Channels: twitchtest.MustChannels("alpha")},
		failDials: headlessDials,
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)),
			stepAdvance(5 * time.Minute),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected", "error err=chat reconnect attempts exhausted"}),
			Readers: []string{"reader0", "nil", "nil"}, Closed: []int{0}, Done: true},
		wantErrIs: headlessDialErrs[5],
	},
	{
		name:      "an auth failure while reconnecting ends an interactive run",
		config:    Config{Channels: twitchtest.MustChannels("alpha"), MaxReconnects: interactive},
		failDials: map[int]error{1: errDialRefused, 2: errDialRefused, 3: fmt.Errorf("refresh: %w", twitch.ErrAuthFailed)},
		steps: []runStep{
			stepSend(0, upRoomState("alpha")), stepSend(0, upConnection(twitch.ConnectionEventDisconnect, nil)),
			stepAdvance(5 * time.Minute),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"gap disconnected", "error err=refresh: twitch authentication failed"}),
			Readers: []string{"reader0", "nil", "nil"}, Closed: []int{0}, Done: true},
		wantErrIs: twitch.ErrAuthFailed,
	},
	{
		name:   "an auth failure disconnect ends an interactive run",
		config: Config{Channels: twitchtest.MustChannels("alpha"), MaxReconnects: interactive},
		steps: []runStep{
			stepSend(0, upRoomState("alpha")),
			stepSend(0, upConnection(twitch.ConnectionEventDisconnect, fmt.Errorf("login: %w", twitch.ErrAuthFailed))),
		},
		want: runTrace{Events: pinEvents(pinReady, []string{"error err=login: twitch authentication failed"}),
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
		wantErrIs: twitch.ErrAuthFailed,
	},
	{
		name:   "a terminal reader error ends an interactive run",
		config: Config{Channels: twitchtest.MustChannels("alpha"), MaxReconnects: interactive},
		wrap: func(f *fakeClient) Reader {
			return &terminalReader{fakeClient: f, err: errSubscriptionRevoked}
		},
		steps: []runStep{stepSend(0, upRoomState("alpha")), stepCloseUpstream(0)},
		want: runTrace{Events: pinEvents(pinReady, []string{"error err=subscription revoked"}),
			Readers: []string{"reader0", "nil"}, Closed: []int{0}, Done: true},
		wantErrIs: errSubscriptionRevoked,
	},
}

var errSubscriptionRevoked = errors.New("subscription revoked")
