package automation

import "testing"

// TestWireValues pins the published and persisted transport and record
// discriminator strings.
func TestWireValues(t *testing.T) {
	tests := []struct {
		name string
		got  string
		wire string
	}{
		{"TransportIRC", string(TransportIRC), "irc"},
		{"TransportEventSub", string(TransportEventSub), "eventsub"},
		{"TransportHelix", string(TransportHelix), "helix"},
		{"RecordTypeSendResult", RecordTypeSendResult, "send_result"},
		{"SourceLive", SourceLive, "live"},
		{"SourceHistory", SourceHistory, "history"},
		{"SourceLocal", SourceLocal, "local"},
		{"TimeSourceReceived", TimeSourceReceived, "received"},
	}
	for _, tt := range tests {
		if tt.got != tt.wire {
			t.Errorf("%s = %q, want wire value %q", tt.name, tt.got, tt.wire)
		}
	}
}
