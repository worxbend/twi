package chatservice

import "testing"

// TestGapReasonWireValues pins the persisted and published gap cause strings
// and which reasons end capture coverage.
func TestGapReasonWireValues(t *testing.T) {
	tests := []struct {
		reason      GapReason
		wire        string
		invalidates bool
	}{
		{GapUpstreamOverflow, "upstream_overflow", false},
		{GapAuthorizationFailed, "authorization_failed", true},
		{GapDisconnected, "disconnected", true},
		{GapReconnecting, "reconnecting", true},
	}
	for _, tt := range tests {
		if string(tt.reason) != tt.wire {
			t.Errorf("GapReason %q, want wire value %q", tt.reason, tt.wire)
		}
		if got := tt.reason.InvalidatesReadiness(); got != tt.invalidates {
			t.Errorf("%s.InvalidatesReadiness() = %t, want %t", tt.reason, got, tt.invalidates)
		}
	}
}
