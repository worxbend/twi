package widget

// statusMetric is one telemetry segment of the status bar: its exact text
// plus the semantic role that decides how statusLine styles it.
type StatusMetric struct {
	Text string
	Kind StatusMetricKind
}

type StatusMetricKind int

const (
	// metricLive is the LIVE/OFFLINE badge (and its elapsed time): the one
	// segment allowed to shout.
	MetricLive StatusMetricKind = iota
	// metricRecording is the REC badge for debug recording.
	MetricRecording
	// metricCount is audience telemetry (viewers, followers, subs).
	MetricCount
	// metricSystem is twi's own telemetry (cpu, mem, fps, chat rate).
	MetricSystem
)
