package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestHistoryPruneDefaultsToSevenDayRetention(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runHistory(context.Background(), []string{"prune", "--help"}, &stdout, &stderr); code != 0 {
		t.Fatal(code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "retained age (default 168h0m0s)") {
		t.Fatalf("prune help lacks the 7-day retention default:\n%s", stdout.String())
	}
}
