package automation

import "testing"

// TestWireValues pins the published and persisted transport, authorization
// and record discriminator strings.
func TestWireValues(t *testing.T) {
	tests := []struct {
		name string
		got  string
		wire string
	}{
		{"TransportIRC", string(TransportIRC), "irc"},
		{"TransportEventSub", string(TransportEventSub), "eventsub"},
		{"TransportHelix", string(TransportHelix), "helix"},
		{"AuthorizationUser", string(AuthorizationUser), "user"},
		{"AuthorizationApp", string(AuthorizationApp), "app"},
		{"RecordTypeMessage", RecordTypeMessage, "message"},
		{"RecordTypeNotice", RecordTypeNotice, "notice"},
		{"RecordTypeUserNotice", RecordTypeUserNotice, "user_notice"},
		{"RecordTypeSendResult", RecordTypeSendResult, "send_result"},
		{"SourceLive", SourceLive, "live"},
		{"SourceHistory", SourceHistory, "history"},
		{"SourceLocal", SourceLocal, "local"},
		{"TimeSourceReceived", TimeSourceReceived, "received"},
		{"TimeSourceIRCServer", TimeSourceIRCServer, "irc_server"},
		{"TimeSourceEventSubEnvelope", TimeSourceEventSubEnvelope, "eventsub_envelope"},
	}
	for _, tt := range tests {
		if tt.got != tt.wire {
			t.Errorf("%s = %q, want wire value %q", tt.name, tt.got, tt.wire)
		}
	}
}

func TestTransportIsReader(t *testing.T) {
	tests := []struct {
		transport Transport
		reader    bool
	}{
		{TransportIRC, true},
		{TransportEventSub, true},
		{TransportHelix, false},
		{"", false},
		{"IRC", false},
		{"websocket", false},
	}
	for _, tt := range tests {
		if got := tt.transport.IsReader(); got != tt.reader {
			t.Errorf("Transport(%q).IsReader() = %v, want %v", tt.transport, got, tt.reader)
		}
	}
}
