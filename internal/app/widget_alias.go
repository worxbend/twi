package app

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/assets"
	"github.com/worxbend/twi/internal/reveal"
	"github.com/worxbend/twi/internal/theme"
	"github.com/worxbend/twi/internal/twitch"
)

type (
	lineEditor                 = widget.LineEditor
	filterList                 = widget.FilterList
	filterListEffect           = widget.FilterListEffect
	filterListView             = widget.FilterListView
	filterListRows             = widget.FilterListRows
	clipOffsets                = widget.ClipOffsets
	noticeKind                 = widget.NoticeKind
	statusNotice               = widget.StatusNotice
	helixErrorCase             = widget.HelixErrorCase
	keyBinding                 = widget.KeyBinding
	keyContext                 = widget.KeyContext
	keyGroup                   = widget.KeyGroup
	run                        = widget.Run
	lineSpan                   = widget.LineSpan
	formLine                   = widget.FormLine
	formLineKind               = widget.FormLineKind
	activityKind               = widget.ActivityKind
	activityEntry              = widget.ActivityEntry
	activityLog                = widget.ActivityLog
	statusSnapshot             = widget.StatusSnapshot
	statusChannel              = widget.StatusChannel
	statusAlerts               = widget.StatusAlerts
	statusMetric               = widget.StatusMetric
	statusMetricKind           = widget.StatusMetricKind
	systemNotificationFlushMsg = widget.SystemNotificationFlushMsg
	systemNotifications        = widget.SystemNotifications
	preferencesSavedMsg        = widget.PreferencesSavedMsg
	preferenceSaving           = widget.PreferenceSaving
	preferenceWriter           = widget.PreferenceWriter
	SystemNotifier             = widget.SystemNotifier
	SystemNotification         = widget.SystemNotification
)

const metricRecording = widget.MetricRecording
const formField = widget.FormField

func filterListPage(contentHeight int, headerRows int) int {
	return widget.FilterListPage(contentHeight, headerRows)
}

type MalformedNotificationCounter = widget.MalformedNotificationCounter

func parseClipCommand(draft string) (widget.ClipOffsets, bool, error) {
	return widget.ParseClipCommand(draft)
}
func newPreferenceSaving(store widget.PreferencesStore) widget.PreferenceSaving {
	return widget.NewPreferenceSaving(store)
}
func systemNotificationFromMessage(message twitch.ChatMessage) (widget.SystemNotification, bool) {
	return widget.SystemNotificationFromMessage(message)
}

type PreferencesStore = widget.PreferencesStore

const helixAuthFailedDetail = widget.HelixAuthFailedDetail
const noticeSuccess = widget.NoticeSuccess
const noticeError = widget.NoticeError
const noticeInfo = widget.NoticeInfo
const keyContextSidebar = widget.KeyContextSidebar
const formError = widget.FormError
const activityFollow = widget.ActivityFollow
const activityCheer = widget.ActivityCheer

type MessageDropCounter = widget.MessageDropCounter

func renderRunsUnpadded(width int, background string, runs ...widget.Run) (string, int) {
	return widget.RenderRunsUnpadded(width, background, runs...)
}
func builtInEmojiEntries() []assets.EmoteEntry {
	return widget.BuiltInEmojiEntries()
}
func padFormLines(lines []widget.FormLine, width int, height int) []widget.FormLine {
	return widget.PadFormLines(lines, width, height)
}

const formSelected = widget.FormSelected
const keyGroupSession = widget.KeyGroupSession
const keyGroupDisplay = widget.KeyGroupDisplay
const keyContextPicker = widget.KeyContextPicker

func formatClipOffsets(offsets widget.ClipOffsets) string {
	return widget.FormatClipOffsets(offsets)
}
func keycap(label string, tokens theme.Tokens) widget.Run {
	return widget.Keycap(label, tokens)
}
func sampleProcessCPUTime() (time.Duration, bool) {
	return widget.SampleProcessCPUTime()
}
func formLines(kind widget.FormLineKind, texts ...string) []widget.FormLine {
	return widget.FormLines(kind, texts...)
}

const activityMembership = widget.ActivityMembership
const filterListEmptyRow = widget.FilterListEmptyRow
const keyGroupChannels = widget.KeyGroupChannels
const metricCount = widget.MetricCount
const activityClip = widget.ActivityClip

func backgroundSpaces(count int, background string) string {
	return widget.BackgroundSpaces(count, background)
}
func handleFilterListKey(msg tea.KeyPressMsg, list *widget.FilterList, rows func() int, page int) widget.FilterListEffect {
	return widget.HandleFilterListKey(msg, list, rows, page)
}

const keyGroupChat = widget.KeyGroupChat

func listWindowStart(selected int, total int, height int) int {
	return widget.ListWindowStart(selected, total, height)
}

const metricSystem = widget.MetricSystem

func styledText(text string, foreground string, background string, bold bool) string {
	return widget.StyledText(text, foreground, background, bold)
}

const activityIRCEvent = widget.ActivityIRCEvent
const activityStreamStatus = widget.ActivityStreamStatus

func helixUserMessage(err error, missingScope string, extra ...widget.HelixErrorCase) string {
	return widget.HelixUserMessage(err, missingScope, extra...)
}

const noticeProgress = widget.NoticeProgress
const keyContextGlobal = widget.KeyContextGlobal

func styleFormLines(tokens theme.Tokens, lines []widget.FormLine, width int) []string {
	return widget.StyleFormLines(tokens, lines, width)
}

const pickerSelectedPrefix = widget.PickerSelectedPrefix

func helpGroupLine(group widget.KeyGroup) string {
	return widget.HelpGroupLine(group)
}

const keyGroupView = widget.KeyGroupView
const keyContextStreamInfo = widget.KeyContextStreamInfo
const formHeader = widget.FormHeader
const formSuccess = widget.FormSuccess
const activityChannel = widget.ActivityChannel

func stepSelection(key string, selected int, count int, page int) (int, bool) {
	return widget.StepSelection(key, selected, count, page)
}

type ModerationSource = widget.ModerationSource

func filterListHeaderRows(status string) int {
	return widget.FilterListHeaderRows(status)
}
func stylePickerLines(tokens theme.Tokens, rows widget.FilterListRows, width int) []string {
	return widget.StylePickerLines(tokens, rows, width)
}
func queryHeader(prompt string, query string) string {
	return widget.QueryHeader(prompt, query)
}

const formQuiet = widget.FormQuiet

type MembershipSource = widget.MembershipSource

func newActivityLog() widget.ActivityLog {
	return widget.NewActivityLog()
}

const metricLive = widget.MetricLive

func renderStatusBar(snapshot widget.StatusSnapshot, width int, tokens theme.Tokens) string {
	return widget.RenderStatusBar(snapshot, width, tokens)
}
func styleLineSpans(line string, width int, base widget.Run, spans ...widget.LineSpan) string {
	return widget.StyleLineSpans(line, width, base, spans...)
}
func newSystemNotifications(clock reveal.Clock) widget.SystemNotifications {
	return widget.NewSystemNotifications(clock)
}
func drawnSelection(selected int, count int) int {
	return widget.DrawnSelection(selected, count)
}

type ChannelJoiner = widget.ChannelJoiner

func renderRuns(width int, background string, runs ...widget.Run) string {
	return widget.RenderRuns(width, background, runs...)
}
func separatorRun(text string, tokens theme.Tokens) widget.Run {
	return widget.SeparatorRun(text, tokens)
}
func contextHelpLine(context widget.KeyContext) string {
	return widget.ContextHelpLine(context)
}
func compactHelpLine() string {
	return widget.CompactHelpLine()
}
func liveNotices(now time.Time, notices ...widget.StatusNotice) []widget.StatusNotice {
	return widget.LiveNotices(now, notices...)
}

type UserStateSource = widget.UserStateSource

const (
	statusNoticeLifetime          = widget.StatusNoticeLifetime
	maxActivityEntries            = widget.MaxActivityEntries
	maxSeenFollowerIDs            = widget.MaxSeenFollowerIDs
	membershipActivityBurst       = widget.MembershipActivityBurst
	systemNotificationWindow      = widget.SystemNotificationWindow
	statusWidthFullMetrics        = widget.StatusWidthFullMetrics
	statusWidthCompactMetrics     = widget.StatusWidthCompactMetrics
	statusWidthChannelCount       = widget.StatusWidthChannelCount
	statusWidthUnreadCount        = widget.StatusWidthUnreadCount
	statusWidthNotification       = widget.StatusWidthNotification
	statusWidthFilterSummary      = widget.StatusWidthFilterSummary
	statusWidthFullFocusInfo      = widget.StatusWidthFullFocusInfo
	statusWidthFocusOnly          = widget.StatusWidthFocusOnly
	statusWidthFeedback           = widget.StatusWidthFeedback
	statusWidthDetailMultiChannel = widget.StatusWidthDetailMultiChannel
)

var (
	keyBindings   = widget.KeyBindings
	compactFooter = widget.CompactFooter
)

func pickerSelectedLine(selected, total, height int) int {
	return widget.PickerSelectedLine(selected, total, height)
}

func sanitizeTypedText(text string) string {
	return widget.SanitizeTypedText(text)
}

func deleteLastGrapheme(text string) string {
	return widget.DeleteLastGrapheme(text)
}

func cheerActivityText(message twitch.ChatMessage) string {
	return widget.CheerActivityText(message)
}
