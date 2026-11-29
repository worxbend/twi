package app

import (
	"context"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/debuglog"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	defaultShellWidth  = 88
	defaultShellHeight = 22
)

type shellModel struct {
	// --- collaborators and configuration, set once when the shell is built
	//
	// services holds everything this shell reaches Twitch through.
	services       twitchServices
	settings       shellSettings
	debugLogger    debuglog.Logger
	terminalOutput io.Writer
	// lifetime is cancelled when the shell exits, so an in-flight Twitch call
	// is abandoned on quit instead of holding the process open. Nil in tests
	// that build a model directly; see lifetimeContext.
	lifetime       context.Context
	theme          theme.Palette
	animationMode  string
	avatarMode     string
	mouseEnabled   bool
	debugRecording bool
	recorder       RecordingFailures
	recorderError  error
	// sourceDetail names where chat is coming from ("live IRC", "mock") for
	// the status line.
	sourceDetail string

	// --- chat content
	//
	// channels holds the per-channel state: backlog, scroll position,
	// composer text, connection status.
	channels *channelStateSet
	// rowCache memoizes per-message rendered rows across repaints. It is a
	// pointer so the copies Bubble Tea makes on every Update share one cache.
	rowCache *chatRowCache
	// incoming and nextIncoming drive the mock source; nextReveal numbers
	// reveal IDs for every source.
	incoming     []twitch.ChatMessage
	nextIncoming int
	nextReveal   int

	// --- terminal and focus
	width           int
	height          int
	focus           shellFocus
	terminalFocused bool
	activeTab       shellTab

	// --- grouped state, each covered by its own type below
	display  displayState
	panes    paneState
	frames   frameState
	activity activityState
	metrics  channelMetricsState
	runtime  runtimeMetricsState
	emotes   emoteIndexState

	// --- overlays and tabs
	palette             commandPaletteState
	themeSettings       themeSettingsState
	emotePicker         emotePickerState
	channelPicker       channelPickerState
	categoryPicker      categoryPickerState
	mentionAutocomplete mentionAutocompleteState
	streamInfo          streamInfoState
	markers             streamMarkersState
	helpExpanded        bool
	inspectOpen         bool
	// leaderPending marks an armed space-leader chord.
	leaderPending bool
	// pendingClearChat marks a ctrl+L awaiting confirmation.
	pendingClearChat bool

	// --- in-flight work and one-shot results
	reconnectInFlight         bool
	nextSend                  int
	streamStatusTickScheduled bool
	// streamStatusErrorStreak counts consecutive stream-status poll failures
	// so only the first of a streak is logged (the poll repeats every tick).
	streamStatusErrorStreak   int
	notifications             systemNotifications
	followedChannelList       []broadcast.FollowedChannel
	followedChannelsRequested bool
}

// twitchServices are the collaborators the shell reaches Twitch through.
//
// They are grouped rather than left loose among the model's other fields
// because they are wiring, not state: each is injected once when the shell is
// built and never reassigned, and any of them may be nil when the credentials
// or configuration that would enable it are missing -- which is how twi keeps
// working, with those features quietly off, for someone who has only ever run
// `twi chat --mock`. Separating them makes the fields that remain on
// shellModel recognisably the things that actually change as you use twi.
//
// They arrive through ClientOptions.
type twitchServices struct {
	// client is the chat transport events are read from and sends go to.
	client livechat.Source
	// notifier raises desktop notifications; nil disables them.
	systemNotifier SystemNotifier
	// broadcast runs the broadcast-metadata use cases: the LIVE indicator,
	// follower and subscriber counts, the Stream Info and Misc tabs, category
	// search, /clip, the channel picker's follow list and the broadcaster IDs
	// emote search needs. It caches the token owner's user ID. A nil session,
	// or a nil port inside it, switches those features off.
	broadcast *broadcast.Session
}

var _ tea.Model = shellModel{}

// shellSettings is what the shell keeps of its config: the UI preferences it
// applies and saves, and the signed-in login (whose mentions are highlighted)
// and configured channels. Unlike config.Config it holds no credential.
type shellSettings struct {
	prefs     config.UIPreferences
	identity  config.SessionIdentity
	prefsFile config.PreferencesFile
}

// newShellModel builds the parts of the model that come from configuration,
// which is everything both the mock and live sources share.
//
// It exists because the two constructors were maintained by hand and drifted:
// the live one silently never read cfg.UI.MessageLayout, BadgeMode,
// HighlightEmotes or FullUsername, so four settings that config parses,
// doctor validates and the display toggles persist to disk did nothing in the
// only mode that talks to Twitch. Callers add only their source-specific
// tail, so a new feature flag cannot be wired into one path and not the other.
func newShellModel(channel string, cfg config.Config, clock reveal.Clock) shellModel {
	animationConfig := animationConfigFor(cfg.UI.AnimationMode)
	channels := newChannelStateSet(
		configuredChannels(channel, cfg.Chat.DefaultChannels),
		animationConfig,
		clock,
		cfg.Chat.ScrollbackLimit,
	)
	return shellModel{
		channels:      channels,
		rowCache:      newChatRowCache(),
		theme:         theme.Resolve(cfg.UI.ThemeName, theme.Palette(cfg.UI.ThemeCustom)),
		animationMode: string(animationConfig.Mode),
		mouseEnabled:  cfg.UI.EnableMouse,
		avatarMode:    cfg.UI.AvatarMode,
		display: displayState{
			messageLayout:   display.NormalizeLayoutMode(cfg.UI.MessageLayout),
			badgeMode:       display.NormalizeBadgeMode(cfg.UI.BadgeMode),
			highlightEmotes: cfg.UI.HighlightEmotes,
			fullUsername:    cfg.UI.FullUsername,
		},
		panes: paneState{
			sidebarWidthOverride:  cfg.UI.SidebarWidth,
			activityWidthOverride: cfg.UI.ActivityWidth,
		},
		debugRecording: cfg.Debug.Enabled,
		settings:       shellSettings{prefs: cfg.UI, identity: cfg.Identity(), prefsFile: cfg.PreferencesFile()},
		activity: activityState{
			// -1 means "no membership burst is being coalesced". Zero would
			// name the first activity row as an open burst before one exists.
			membershipBurstIndex: -1,
		},
		width:           defaultShellWidth,
		height:          defaultShellHeight,
		focus:           focusChat,
		terminalFocused: true,
		notifications:   newSystemNotifications(clock),
	}
}

func newLiveModelWithClockAndOptions(channel string, cfg config.Config, client livechat.Source, clock reveal.Clock, opts ClientOptions) shellModel {
	model := newShellModel(channel, cfg, clock)
	active := model.channels.activeState()
	active.status = livechat.ConnectionState{
		Status:  livechat.ConnectionConnecting,
		Channel: active.name,
		Detail:  "connecting to Twitch IRC",
		At:      time.Now(),
	}

	model.sourceDetail = "live IRC"
	if opts.SourceDetail != "" {
		model.sourceDetail = opts.SourceDetail
	}
	model.services = twitchServices{
		client:         client,
		systemNotifier: opts.SystemNotifier,
		broadcast:      opts.Broadcast,
	}
	model.emotes.emoteIndex = opts.EmoteIndex
	model.emotes.emoteEntries = make(map[string][]assets.EmoteEntry)
	model.emotes.emoteEntriesRequested = make(map[string]bool)
	model.debugLogger = opts.DebugLogger
	model.recorder = opts.Recorder
	return model
}

func (m shellModel) Init() tea.Cmd {
	return tea.Batch(
		m.nextRecorderErrorCommand(),
		m.nextIncomingCommand(),
		m.nextClientMessageCommand(),
		m.nextConnectionStateCommand(),
		m.nextClientMembershipCommand(),
		m.nextClientUserStateCommand(),
		m.nextClientModerationCommand(),
		m.scheduleFrameTick(),
		m.resolveStreamStatusCommand(),
		m.scheduleStreamStatusTick(),
		m.resolveChannelMetricsCommand(),
		m.scheduleChannelMetricsTick(),
	)
}

// activeChannelState returns the state of the active channel. Tests that
// build a shellModel directly may leave channels nil; the fallback set is
// stored on the model so mutations through the returned state persist rather
// than landing in a throwaway set that is rebuilt on every call.
func (m *shellModel) activeChannelState() *channelState {
	if m.channels == nil {
		m.channels = newChannelStateSet([]string{"chat"}, animationConfigFor(m.animationMode), nil, config.DefaultScrollbackLimit)
	}
	return m.channels.activeState()
}

func (m shellModel) activeChannelName() string {
	if m.channels == nil {
		return "chat"
	}
	return m.channels.activeName()
}

func clampMin(value, minimum int) int {
	if value < minimum {
		return minimum
	}
	return value
}
