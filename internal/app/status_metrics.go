package app

import (
	"context"
	"runtime"
	"runtime/metrics"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/worxbend/twi/internal/app/widget"
	"github.com/worxbend/twi/internal/broadcast"
	"github.com/worxbend/twi/internal/twitch"
)

const (
	streamStatusPollInterval = 60 * time.Second
	chatBitrateWindow        = 5 * time.Second
	memSampleInterval        = 1 * time.Second
	chatRateBuckets          = int(chatBitrateWindow / time.Second)
	heapObjectsBytesMetric   = "/memory/classes/heap/objects:bytes"
)

// rateWindow counts chat bytes in one-second buckets across chatBitrateWindow.
// Add and Sum do not allocate, so a burst does not walk the window and the
// window cannot grow while the animation clock is off.
type rateWindow struct {
	buckets [chatRateBuckets]int
	stamps  [chatRateBuckets]int64 // unix second stored in that bucket
}

func (w *rateWindow) Add(at time.Time, bytes int) {
	sec := at.Unix()
	slot := int(sec % int64(chatRateBuckets))
	if slot < 0 {
		slot += chatRateBuckets
	}
	if w.stamps[slot] != sec {
		w.stamps[slot] = sec
		w.buckets[slot] = 0
	}
	w.buckets[slot] += bytes
}

func (w *rateWindow) Sum(at time.Time) int {
	sec := at.Unix()
	var bytes int
	for i, stamp := range w.stamps {
		age := sec - stamp
		if age < 0 || age >= int64(chatRateBuckets) {
			continue
		}
		bytes += w.buckets[i]
	}
	return bytes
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
	ticks := tickState(m)
	if !m.services.broadcast.Has(broadcast.FeatureStreamStatus) || ticks.streamStatus {
		return nil
	}
	ticks.streamStatus = true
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
// same convention widget.ActivityLog.RecordNewFollowers uses, so twi doesn't
// log a misleading "went live" for a stream that was already live before twi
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
			m.activity.Add(widget.ActivityEntry{
				Kind:    widget.ActivityStreamStatus,
				Channel: state.name,
				Text:    text,
			})
		}
	}
}

// recordChatBytes tracks incoming chat message size for the derived "chat
// bitrate" status-bar figure. Twitch does not expose stream ingest/encode
// bitrate through any public API, so this reports actual chat-message
// throughput instead of implying a stream encode bitrate. at is the shell
// clock at the update that delivered the message. Fixed buckets stay bounded
// when the animation clock never ticks.
func recordChatBytes(m *shellModel, message twitch.ChatMessage, at time.Time) {
	m.runtime.chatRate.Add(at, len(message.Text))
}

// sampleResourceUsage records a CPU-time delta on every animation tick and
// the current Go heap object bytes at most once per memSampleInterval. These
// are sampled here (not read fresh inside View()) so View() stays a pure
// function of already-ticked model state instead of reading live,
// ever-changing runtime stats mid-render. CPU time is cheap to sample every
// tick. Heap bytes come from runtime/metrics, which does not stop the world
// the way runtime.ReadMemStats does, and the read is still throttled to the
// cadence the status bar's mem=NNMB figure needs. Unavailable on platforms
// without widget.SampleProcessCPUTime support (see
// internal/app/widget/status_metrics_unix.go and status_metrics_other.go).
// CPU time is a sum over all threads, so the raw delta/wall ratio can exceed
// 1 on a multicore machine; dividing by NumCPU normalizes cpuPercent to the
// usual 0-100 scale.
func sampleResourceUsage(m *shellModel, now time.Time) {
	cpuTime, ok := widget.SampleProcessCPUTime()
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
		if m.runtime.heapSamples == nil {
			m.runtime.heapSamples = []metrics.Sample{{Name: heapObjectsBytesMetric}}
		}
		metrics.Read(m.runtime.heapSamples)
		m.runtime.memoryMB = float64(m.runtime.heapSamples[0].Value.Uint64()) / (1024 * 1024)
		m.runtime.memSampleAt = now
	}
}

// chatBitrateBps returns chat-message bytes per second over chatBitrateWindow.
func chatBitrateBps(m shellModel) float64 {
	return float64(m.runtime.chatRate.Sum(m.now())) / chatBitrateWindow.Seconds()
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
	cpuSampleAt   time.Time
	cpuSampleTime time.Duration
	cpuPercent    float64
	cpuAvailable  bool
	memSampleAt   time.Time
	memoryMB      float64
	heapSamples   []metrics.Sample
	chatRate      rateWindow
}
