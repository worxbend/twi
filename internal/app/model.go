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
	services        twitchServices
	effectiveConfig config.Config
	debugLogger     debuglog.Logger
	terminalOutput  io.Writer
	// lifetime is cancelled when the shell exits, so an in-flight Twitch call
	// is abandoned on quit instead of holding the process open. Nil in tests
	// that build a model directly; see lifetimeContext.
	lifetime context.Context
	theme    theme.Palette
	// mentionLogin is the login whose mentions are highlighted -- whoever
	// the OAuth token belongs to.
	mentionLogin   string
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
	// selfBroadcasterID is the token owner's Twitch user ID, resolved once
	// and needed by every broadcaster-scoped Helix call.
	selfBroadcasterID string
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
// The set mirrors ClientOptions, which is how they arrive.
type twitchServices struct {
	// client is the chat transport events are read from and sends go to.
	client livechat.Source
	// notifier raises desktop notifications; nil disables them.
	systemNotifier SystemNotifier
	// streamStatusResolver backs the LIVE indicator.
	streamStatusResolver broadcast.StreamLookup
	// channelManager reads and writes the Stream Info tab's fields.
	channelManager broadcast.ChannelManager
	// gameLookup resolves a category name to a Twitch game ID.
	gameLookup broadcast.GameLookup
	// userLookup resolves logins to user IDs, for the broadcaster ID the
	// Helix calls need and for channel-specific emote autocomplete.
	userLookup broadcast.UserLookup
	// markerManager creates and lists the Misc tab's stream markers.
	markerManager broadcast.MarkerManager
	// clipManager backs the /clip command.
	clipManager broadcast.ClipManager
	// followerLookup and subscriptionLookup back the status line's counts.
	followerLookup     broadcast.FollowerLookup
	subscriptionLookup broadcast.SubscriptionLookup
	// followedChannels backs the channel picker's autocomplete.
	followedChannels broadcast.FollowedChannelLookup
}

var _ tea.Model = shellModel{}

// newShellModel builds the parts of the model that come from configuration,
// which is everything both the mock and live sources share.
//
// It exists because the two constructors were maintained by hand and drifted:
// the live one silently never read cfg.Features.MessageLayout, BadgeMode,
// HighlightEmotes or FullUsername, so four settings that config parses,
// doctor validates and the display toggles persist to disk did nothing in the
// only mode that talks to Twitch. Callers add only their source-specific
// tail, so a new feature flag cannot be wired into one path and not the other.
func newShellModel(channel string, cfg config.Config, clock reveal.Clock) shellModel {
	animationConfig := animationConfigFor(cfg.Features.AnimationMode)
	channels := newChannelStateSet(
		configuredChannels(channel, cfg.DefaultChannels),
		animationConfig,
		clock,
		cfg.Features.ScrollbackLimit,
	)
	return shellModel{
		channels:      channels,
		rowCache:      newChatRowCache(),
		theme:         cfg.ResolveTheme(),
		mentionLogin:  cfg.Twitch.Username,
		animationMode: string(animationConfig.Mode),
		mouseEnabled:  cfg.Features.EnableMouse,
		avatarMode:    cfg.Features.AvatarMode,
		display: displayState{
			messageLayout:   display.NormalizeLayoutMode(cfg.Features.MessageLayout),
			badgeMode:       display.NormalizeBadgeMode(cfg.Features.BadgeMode),
			highlightEmotes: cfg.Features.HighlightEmotes,
			fullUsername:    cfg.Features.FullUsername,
		},
		panes: paneState{
			sidebarWidthOverride:  cfg.Features.SidebarWidth,
			activityWidthOverride: cfg.Features.ActivityWidth,
		},
		debugRecording:  cfg.Debug.Enabled,
		effectiveConfig: cfg,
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
		client:               client,
		systemNotifier:       opts.SystemNotifier,
		streamStatusResolver: opts.StreamStatusResolver,
		channelManager:       opts.ChannelManager,
		gameLookup:           opts.GameLookup,
		userLookup:           opts.UserLookup,
		markerManager:        opts.MarkerManager,
		followerLookup:       opts.FollowerLookup,
		subscriptionLookup:   opts.SubscriptionLookup,
		clipManager:          opts.ClipManager,
		followedChannels:     opts.FollowedChannels,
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
