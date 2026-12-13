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
	client         livechat.Source
	systemNotifier SystemNotifier
	// A nil session, or a nil port inside it, switches broadcast features off.
	broadcast *broadcast.Session
}

var _ tea.Model = shellModel{}

// shellSettings is the shell's config with no credential, unlike config.Config.
type shellSettings struct {
	prefs    config.UIPreferences
	identity config.SessionIdentity
	saving   widget.PreferenceSaving
	notice   widget.StatusNotice
}

// newShellModel builds the shared mock and live shell so one display setting cannot be missed.
func newShellModel(channel string, cfg config.Config, clock reveal.Clock) shellModel {
	animationConfig := animationConfigFor(cfg.UI.AnimationMode)
	channels := newChannelStateSet(
		configuredChannels(channel, cfg.Chat.DefaultChannels),
		animationConfig,
		clock,
		cfg.Chat.ScrollbackLimit,
	)
	model := shellModel{
		shellEnv: shellEnv{
			lifetime:      context.Background(),
			channels:      channels,
			settings:      shellSettings{prefs: cfg.UI, identity: cfg.Identity()},
			notifications: widget.NewSystemNotifications(clock),
			channelOpMu:   new(sync.Mutex),
		},
		lookState: lookState{
			motion:         motionSetting{config: animationConfig},
			mouseEnabled:   cfg.UI.EnableMouse,
			showAvatars:    cfg.UI.AvatarMode.ShowsAvatars(),
			debugRecording: cfg.Debug.Enabled,
			emojiIcons:     true,
			display: displayState{
				messageLayout:   display.NormalizeLayoutMode(string(cfg.UI.MessageLayout)),
				badgeMode:       display.NormalizeBadgeMode(string(cfg.UI.BadgeMode)),
				highlightEmotes: cfg.UI.HighlightEmotes,
				fullUsername:    cfg.UI.FullUsername,
			},
		},
		flightState: flightState{ticks: new(tickScheduleState)},
		panes: paneState{
			sidebarWidthOverride:  cfg.UI.SidebarWidth,
			activityWidthOverride: cfg.UI.ActivityWidth,
		},
		activity: widget.NewActivityLog(),
		termState: termState{
			width:           defaultShellWidth,
			height:          defaultShellHeight,
			focus:           focusChat,
			terminalFocused: true,
		},
	}
	setTheme(&model, theme.Resolve(cfg.UI.ThemeName, theme.Palette(cfg.UI.ThemeCustom)))
	return model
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
	model.emotes.emoteLoadedID = make(map[string]string)
	model.emotes.emotePendingID = make(map[string]string)
	model.debugLogger = opts.DebugLogger
	model.recorder = opts.Recorder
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
