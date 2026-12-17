package widget

import (
	"testing"

	"github.com/worxbend/twi/internal/theme"
)

func TestMetricsSegmentEmptyReturnsNilAcrossWidths(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	tests := []struct {
		name    string
		width   int
		metrics []StatusMetric
	}{
		{name: "narrow nil", width: StatusWidthCompactMetrics - 1, metrics: nil},
		{name: "narrow empty", width: 40, metrics: []StatusMetric{}},
		{name: "compact lower bound nil", width: StatusWidthCompactMetrics, metrics: nil},
		{name: "compact mid empty", width: 75, metrics: []StatusMetric{}},
		{name: "compact upper bound nil", width: StatusWidthFullMetrics - 1, metrics: nil},
		{name: "full lower bound nil", width: StatusWidthFullMetrics, metrics: nil},
		{name: "full wide empty", width: 140, metrics: []StatusMetric{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := metricsSegment(tt.metrics, true, tt.width, tokens); got != nil {
				t.Fatalf("metricsSegment(empty, width=%d) = %#v, want nil", tt.width, got)
			}
		})
	}
}

func TestMetricsSegmentWidthBreakpoints(t *testing.T) {
	tokens := theme.For(theme.DefaultPalette())
	metrics := []StatusMetric{
		{Text: "LIVE 0:05", Kind: MetricLive},
		{Text: "42 viewers", Kind: MetricCount},
	}
	if got := metricsSegment(metrics, true, StatusWidthCompactMetrics-1, tokens); got != nil {
		t.Fatalf("narrow width returned %#v, want nil", got)
	}
	compact := metricsSegment(metrics, true, StatusWidthCompactMetrics, tokens)
	for _, run := range compact {
		if run.Text == "42 viewers" {
			t.Fatalf("compact width included second metric: %#v", compact)
		}
	}
	full := metricsSegment(metrics, true, StatusWidthFullMetrics, tokens)
	foundSecond := false
	for _, run := range full {
		if run.Text == "42 viewers" {
			foundSecond = true
		}
	}
	if !foundSecond {
		t.Fatalf("full width omitted second metric: %#v", full)
	}
}
