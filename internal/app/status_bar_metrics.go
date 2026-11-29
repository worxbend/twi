package app

import (
	"fmt"
	"time"
)

// statusMetric is one telemetry segment of the status bar: its exact text
// plus the semantic role that decides how statusLine styles it.
type statusMetric struct {
	text string
	kind statusMetricKind
}

type statusMetricKind int

const (
	// metricLive is the LIVE/OFFLINE badge (and its elapsed time): the one
	// segment allowed to shout.
	metricLive statusMetricKind = iota
	// metricRecording is the REC badge for debug recording.
	metricRecording
	// metricCount is audience telemetry (viewers, followers, subs).
	metricCount
	// metricSystem is twi's own telemetry (cpu, mem, fps, chat rate).
	metricSystem
)

// statusMetricParts renders the LIVE/REC telemetry segments of the status
// bar. debugRecording is cfg.Debug.Enabled: twi's own debug-log recording,
// the only "recording" concept this app has. now is the zero time before the
// animation clock's first tick (animation disabled, or no Update() cycle has
// run yet), in which case elapsed/pulse render as static, deterministic
// values instead of reading the wall clock directly from View().
func (m shellModel) statusMetricParts(now time.Time, debugRecording bool) []statusMetric {
	active := m.activeChannelState()
	pulse := statusPulse(now)

	parts := make([]statusMetric, 0, 8)
	switch {
	case !active.stream.known:
		// No Get Streams result yet (no resolver, or the first poll is still
		// in flight): claiming OFFLINE would be a false signal.
	case active.stream.live:
		parts = append(parts, statusMetric{
			text: pulseLabel("LIVE", pulse) + " " + formatElapsed(liveElapsed(now, active.stream.since)),
			kind: metricLive,
		})
		if active.stream.viewerCount > 0 {
			parts = append(parts, statusMetric{text: fmt.Sprintf("viewers=%d", active.stream.viewerCount), kind: metricCount})
		}
	default:
		parts = append(parts, statusMetric{text: "OFFLINE", kind: metricLive})
	}
	// Follower and subscriber counts are the logged-in account's, not the
	// active channel's; next to another channel's viewers they would read as
	// that channel's.
	if isOwnChannel(active.name, m.settings.identity.Login) {
		if m.metrics.followerCountKnown {
			parts = append(parts, statusMetric{text: fmt.Sprintf("followers=%d", m.metrics.followerCount), kind: metricCount})
		}
		if m.metrics.subscriberCountKnown {
			parts = append(parts, statusMetric{text: fmt.Sprintf("subs=%d", m.metrics.subscriberCount), kind: metricCount})
		}
	}
	if debugRecording {
		parts = append(parts, statusMetric{text: pulseLabel("REC", pulse), kind: metricRecording})
	}
	if m.runtime.cpuAvailable {
		parts = append(parts, statusMetric{text: fmt.Sprintf("cpu=%.0f%%", m.runtime.cpuPercent), kind: metricSystem})
	}
	parts = append(parts, statusMetric{text: fmt.Sprintf("mem=%.0fMB", m.runtime.memoryMB), kind: metricSystem})
	parts = append(parts, statusMetric{text: fmt.Sprintf("fps=%.0f", m.fps()), kind: metricSystem})
	parts = append(parts, statusMetric{text: fmt.Sprintf("chat=%.1fKB/s", m.chatBitrateBps()/1024), kind: metricSystem})
	return parts
}

// metricsNow returns the animation clock's last tick time (the zero time
// before the first tick). Status metrics deliberately never fall back to the
// wall clock: View() must stay a pure function of already-ticked model
// state, matching how the rest of the app (chat reveal, scene flash) is
// tested with an injectable clock rather than free-floating real time.
func (m shellModel) metricsNow() time.Time {
	return m.frames.lastFrameAt
}

// statusPulse reports whether a pulsing status label (LIVE, REC) is in its
// "on" half-second. The zero time (animation clock not ticking yet) reads as
// on so the badge renders solid instead of dimmed before the first frame.
func statusPulse(now time.Time) bool {
	return now.IsZero() || (now.UnixMilli()/500)%2 == 0
}

// liveElapsed returns the on-air duration as of now, or zero when now or
// liveSince hasn't been established yet.
func liveElapsed(now, liveSince time.Time) time.Duration {
	if now.IsZero() || liveSince.IsZero() {
		return 0
	}
	return now.Sub(liveSince)
}

func pulseLabel(label string, on bool) string {
	if on {
		return label
	}
	return "·" + label
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	hours := total / 3600
	minutes := (total % 3600) / 60
	seconds := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	}
	return fmt.Sprintf("%d:%02d", minutes, seconds)
}
