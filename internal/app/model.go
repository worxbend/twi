package app

import (
	"context"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/config"
	"github.com/worxbend/twi/internal/display"
	"github.com/worxbend/twi/internal/livechat"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/theme"
)

const (
	defaultShellWidth  = 88
	defaultShellHeight = 22
)

type shellModel struct {
	shellEnv
	termState
	lookState
	surfaceState
	flightState

	frames   frameState
	panes    paneState
	activity widget.ActivityLog
	metrics  channelMetricsState
	runtime  runtimeMetricsState
	emotes   emoteIndexState
	overlays overlayStack
}

// twitchServices is the Twitch wiring injected once when the shell is built.
// A nil field leaves that feature off, which is how `twi chat --mock` runs.
type twitchServices struct {
	client livechat.Source
	// sender is ClientOptions.Sender, else client when it can send.
	sender         livechat.Sender
	systemNotifier SystemNotifier
	// A nil session, or a nil port inside it, switches broadcast features off.
	broadcast *broadcast.Session
}

var _ tea.Model = shellModel{}

// shellSettings is what the shell keeps of its config.ShellSettings.
type shellSettings struct {
	prefs    config.UIPreferences
	identity config.SessionIdentity
	saving   widget.PreferenceSaving
	notice   widget.StatusNotice
}

// newShellModel builds the shared mock and live shell so one display setting cannot be missed.
func newShellModel(channel string, shell config.ShellSettings, clock reveal.Clock) shellModel {
	animationConfig := animationConfigFor(shell.UI.AnimationMode)
	channels := newChannelStateSet(configuredChannels(channel, shell.Identity.Channels), animationConfig, clock, shell.ScrollbackLimit)
	var now func() time.Time // nil throttles notifications on the wall clock
	if clock != nil {
		now = clock.Now
	}
	model := shellModel{
		lifetime:       context.Background(),
		channels:       channels,
		settings:       shellSettings{prefs: shell.UI, identity: shell.Identity},
		notifications:  widget.NewSystemNotifications(now),
		channelOpMu:    new(sync.Mutex),
		motion:         motionSetting{config: animationConfig},
		mouseEnabled:   shell.UI.EnableMouse,
		showAvatars:    shell.UI.AvatarMode.ShowsAvatars(),
		debugRecording: shell.DebugLog,
		display: displayState{
			messageLayout:   display.NormalizeLayoutMode(string(shell.UI.MessageLayout)),
			badgeMode:       display.NormalizeBadgeMode(string(shell.UI.BadgeMode)),
			highlightEmotes: shell.UI.HighlightEmotes,
			fullUsername:    shell.UI.FullUsername,
		},
		ticks:   new(tickScheduleState),
		helpBar: new(helpMemo),
		panes: paneState{
			sidebarWidthOverride:  shell.UI.SidebarWidth,
			activityWidthOverride: shell.UI.ActivityWidth,
		},
		activity:        widget.NewActivityLog(),
		width:           defaultShellWidth,
		height:          defaultShellHeight,
		focus:           focusChat,
		terminalFocused: true,
	}
	setTheme(&model, theme.Resolve(shell.UI.ThemeName, theme.Palette(shell.UI.ThemeCustom)))
	stampUpdate(&model)
	return model
}

func newLiveModelWithClockAndOptions(channel string, shell config.ShellSettings, client livechat.Source, clock reveal.Clock, opts ClientOptions) shellModel {
	model := newShellModel(channel, shell, clock)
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
	sender := opts.Sender
	if sender == nil {
		sender, _ = client.(livechat.Sender)
	}
	model.services = twitchServices{
		client:         client,
		sender:         sender,
		systemNotifier: opts.SystemNotifier,
		broadcast:      opts.Broadcast,
	}
	model.emotes.emoteIndex = opts.EmoteIndex
	model.emotes.emoteEntries = make(map[string][]assets.EmoteEntry)
	model.emotes.emoteLoadedID = make(map[string]string)
	model.emotes.emotePendingID = make(map[string]string)
	model.debugLogger = debugLog{opts.DebugLogger}
	model.recorder = opts.Recorder
	if notice := widget.RedactCredentialText(opts.StartupNotice); notice != "" {
		model.settings.notice = widget.StatusNotice{Kind: widget.NoticeError, Text: notice, At: model.now()}
	}
	model.settings.saving = widget.NewPreferenceSaving(opts.Preferences)
	return model
}

func tickState(m *shellModel) *tickScheduleState {
	if m.ticks == nil {
		m.ticks = new(tickScheduleState)
	}
	return m.ticks
}

func (m shellModel) Init() tea.Cmd {
	return tea.Batch(nextRecorderErrorCommand(m), nextClientMessageCommand(m), nextConnectionStateCommand(m), nextClientMembershipCommand(m), nextClientUserStateCommand(m), nextClientModerationCommand(m), scheduleFrameTick(&m), resolveStreamStatusCommand(m), scheduleStreamStatusTick(&m), resolveChannelMetricsCommand(m), scheduleChannelMetricsTick(&m))
}

// activeChannelState returns the active channel. It is never nil.
func activeChannelState(m shellModel) *channelState {
	return m.channels.activeState()
}

func activeChannelName(m shellModel) string {
	return m.channels.activeName()
}
