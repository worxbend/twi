package widget

// StatusMetric is one telemetry segment of the status bar: its exact text
// plus the semantic role that decides how RenderStatusBar styles it.
type StatusMetric struct {
	Text string
	Kind StatusMetricKind
}

type StatusMetricKind int

const (
	// MetricLive is the LIVE/OFFLINE badge (and its elapsed time): the one
	// segment allowed to shout.
	MetricLive StatusMetricKind = iota
	// MetricRecording is the REC badge for debug recording.
	MetricRecording
	// MetricCount is audience telemetry (viewers, followers, subs).
	MetricCount
	// MetricSystem is twi's own telemetry (cpu, mem, fps, chat rate).
	MetricSystem
)
