package app

import (
	"context"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	streamStatusPollInterval = 60 * time.Second
	chatBitrateWindow        = 5 * time.Second
	memSampleInterval        = 1 * time.Second
)

type chatByteSample struct {
	at    time.Time
	bytes int
}

type streamStatusTickMsg struct{}

type streamStatusResolvedMsg struct {
	results []broadcast.StreamInfo
	err     error
}

// scheduleStreamStatusTick polls Twitch Helix "Get Streams" for every
// configured channel every streamStatusPollInterval. Polling is disabled
// (the stream status resolver is nil) without live credentials or when
// stream_status_mode is "off".
func scheduleStreamStatusTick(m *shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureStreamStatus) || m.streamStatus.tickScheduled {
		return nil
	}
	m.streamStatus.tickScheduled = true
	return tea.Tick(streamStatusPollInterval, func(time.Time) tea.Msg {
		return streamStatusTickMsg{}
	})
}

func resolveStreamStatusCommand(m shellModel) tea.Cmd {
	if !m.services.broadcast.Has(broadcast.FeatureStreamStatus) {
		return nil
	}
	logins := m.channels.channelNames()
	return helixCommand(lifetimeContext(m), m.services.broadcast, func(ctx context.Context, session *broadcast.Session) tea.Msg {
		results, err := session.StreamStatus(ctx, logins)
		return streamStatusResolvedMsg{results: results, err: err}
	})
}

// applyStreamStatusResults updates each open channel's live/offline
// state from a Get Streams poll and, once a channel's status is known from a
// prior poll, logs an activity entry for a live<->offline transition. The
// very first poll for a channel only establishes that baseline silently, the
// same convention activityLog.recordNewFollowers uses, so twi doesn't log a
// misleading "went live" for a stream that was already live before twi
// started.
func applyStreamStatusResults(m *shellModel, results []broadcast.StreamInfo) {
	for _, result := range results {
		state, open := m.channels.lookup(result.UserLogin)
		if !open {
			continue
		}
		wasLive, hadKnownStatus := state.stream.live, state.stream.known
		state.stream.live = result.Live
		state.stream.known = true
		state.stream.viewerCount = result.ViewerCount
		if result.Live {
			state.stream.since = result.StartedAt
		} else {
			state.stream.since = time.Time{}
		}
		if hadKnownStatus && wasLive != result.Live {
			text := "stream went offline"
			if result.Live {
				text = "stream went live"
			}
			m.activity.add(activityEntry{
				Kind:    activityStreamStatus,
				Channel: state.name,
				Text:    text,
			})
		}
	}
}

// recordChatBytes tracks incoming chat message size for the derived "chat
// bitrate" status-bar figure. Twitch does not expose stream ingest/encode
// bitrate through any public API, so this reports actual chat-message
// throughput instead of implying a stream encode bitrate. It trims the
// window itself because advanceFrame - the other trim site - never runs when
// the animation clock is off, which would let the slice grow without bound.
func recordChatBytes(m *shellModel, message twitch.ChatMessage) {
	now := time.Now()
	m.runtime.chatByteSamples = append(m.runtime.chatByteSamples, chatByteSample{
		at:    now,
		bytes: len(message.Text),
	})
	trimChatByteSamples(m, now)
}

// sampleResourceUsage records a CPU-time delta on every animation tick and
// the current Go heap allocation at most once per memSampleInterval. These
// are sampled here (not read fresh inside View()) so View() stays a pure
// function of already-ticked model state instead of reading live,
// ever-changing runtime stats mid-render. CPU time is cheap to sample every
// tick, but runtime.ReadMemStats synchronizes with the garbage collector, so
// it's throttled to a cadence the status bar's mem=NNMB figure actually
// needs. Unavailable on platforms without sampleProcessCPUTime support (see
// status_metrics_unix.go / status_metrics_other.go). CPU time is a sum over
// all threads, so the raw delta/wall ratio can exceed 1 on a multicore
// machine; dividing by NumCPU normalizes cpuPercent to the usual 0-100 scale.
func sampleResourceUsage(m *shellModel, now time.Time) {
	cpuTime, ok := sampleProcessCPUTime()
	if !ok {
		m.runtime.cpuAvailable = false
	} else {
		if !m.runtime.cpuSampleAt.IsZero() {
			wall := now.Sub(m.runtime.cpuSampleAt)
			if wall > 0 {
				m.runtime.cpuPercent = float64(cpuTime-m.runtime.cpuSampleTime) / float64(wall) * 100 / float64(runtime.NumCPU())
				m.runtime.cpuAvailable = true
			}
		}
		m.runtime.cpuSampleAt = now
		m.runtime.cpuSampleTime = cpuTime
	}

	if m.runtime.memSampleAt.IsZero() || now.Sub(m.runtime.memSampleAt) >= memSampleInterval {
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		m.runtime.memoryMB = float64(stats.Alloc) / (1024 * 1024)
		m.runtime.memSampleAt = now
	}
}

// trimChatByteSamples drops samples outside the rolling bitrate window.
func trimChatByteSamples(m *shellModel, now time.Time) {
	cutoff := now.Add(-chatBitrateWindow)
	trimmed := m.runtime.chatByteSamples[:0]
	for _, sample := range m.runtime.chatByteSamples {
		if sample.at.After(cutoff) {
			trimmed = append(trimmed, sample)
		}
	}
	m.runtime.chatByteSamples = trimmed
}

// chatBitrateBps returns the rolling-window chat-message byte throughput.
func chatBitrateBps(m shellModel) float64 {
	if len(m.runtime.chatByteSamples) == 0 {
		return 0
	}
	total := 0
	for _, sample := range m.runtime.chatByteSamples {
		total += sample.bytes
	}
	return float64(total) / chatBitrateWindow.Seconds()
}

// fps is how many animation ticks landed in the last second. The label prints
// that count, so a 200ms rail tick reports about 5 rather than a fixed 10.
func fps(m shellModel) float64 {
	return float64(len(m.frames.frameTimestamps))
}

// runtimeMetricsState is what the status line reports about twi itself --
// processor share, resident memory, and how much chat is arriving.
//
// cpuAvailable is separate from cpuPercent because the sampling is
// platform-specific and simply absent on some systems, where the status line
// must omit the figure rather than claim zero.
type runtimeMetricsState struct {
	cpuSampleAt     time.Time
	cpuSampleTime   time.Duration
	cpuPercent      float64
	cpuAvailable    bool
	memSampleAt     time.Time
	memoryMB        float64
	chatByteSamples []chatByteSample
}
