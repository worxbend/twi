package app

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/worxbend/twi/internal/app/timeline"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/theme"
)

type viewEnv struct {
	tokens       theme.Tokens
	palette      theme.Palette
	layout       shellLayout
	now          time.Time
	frameElapsed time.Duration
	motion       display.MotionMode
	focus        shellFocus
	overlayOpen  bool
}

// shellEnv is embedded on shellModel. channels is a pointer so copies share one set.
// Each channel holds its own row cache on that shared set.
type shellEnv struct {
	services                  twitchServices
	settings                  shellSettings
	debugLogger               debuglog.Logger
	terminalOutput            io.Writer
	lifetime                  context.Context
	recorder                  RecordingFailures
	recorderError             error
	sourceDetail              string
	channels                  *channelStateSet
	timelines                 timeline.Service
	notifications             widget.SystemNotifications
	followedChannels          broadcast.FollowedChannelList
	followedChannelsRequested bool
	channelOpMu               *sync.Mutex
}
type termState struct {
	width           int
	height          int
	focus           shellFocus
	terminalFocused bool
	activeTab       shellTab
}
type lookState struct {
	// theme is shared by every copy of the model and never mutated through
	// the pointer: setTheme swaps in a whole new one.
	theme          *activeTheme
	motion         motionSetting
	showAvatars    bool
	mouseEnabled   bool
	debugRecording bool
	display        displayState
	// emojiIcons is the pane-title glyph set. On, titles use the emoji they
	// have always used. Off, they use one-cell glyphs, because some terminals
	// draw emoji at one cell and shift the frame.
	emojiIcons bool
}
type surfaceState struct {
	mentionAutocomplete mentionAutocompleteState
	streamInfo          streamInfoState
	markers             streamMarkersState
	helpExpanded        bool
	leaderPending       bool // armed space-leader chord
	pendingClearChat    bool // ctrl+L awaiting confirmation
}

// tickScheduleState tracks armed repeating timers on a shared heap struct so
// scheduling performed inside value-receiver shellModel.Init() persists.
type tickScheduleState struct {
	frame          bool
	streamStatus   bool
	channelMetrics bool
}

type flightState struct {
	reconnectInFlight bool
	nextSend          int
	streamStatus      streamStatusPoll
	ticks             *tickScheduleState
	after             afterRoute
}

func makeViewEnv(m shellModel, layout shellLayout) viewEnv {
	return viewEnv{
		tokens:       m.theme.tokens,
		palette:      m.theme.Palette,
		layout:       layout,
		now:          metricsNow(m),
		frameElapsed: frameElapsed(m),
		motion:       m.motion.mode(),
		focus:        m.focus,
		overlayOpen:  anyOverlayOpen(m),
	}
}
