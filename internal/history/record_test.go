package history

import (
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
)

func TestNormalizeObserved(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	eventAt := now.Add(-time.Minute)
	cursor := "stale"
	cases := []struct {
		name    string
		in      automation.Record
		wantErr bool
		want    automation.Record
	}{
		{name: "send result rejected", in: automation.Record{Type: "send_result", Channel: automation.Channel{Login: "alpha"}}, wantErr: true},
		{name: "local record rejected", in: automation.Record{Type: "message", Source: "local", Channel: automation.Channel{Login: "alpha"}}, wantErr: true},
		{name: "invalid channel rejected", in: automation.Record{Type: "message", Channel: automation.Channel{Login: "not a channel"}}, wantErr: true},
		{
			name: "missing times come from now",
			in:   automation.Record{Type: "message", Source: "irc", Channel: automation.Channel{Login: "#Alpha"}, Cursor: &cursor},
			want: automation.Record{SchemaVersion: 1, Type: "message", Source: "history", Channel: automation.Channel{Login: "alpha"}, ReceivedAt: now, EventAt: now, TimeSource: "received"},
		},
		{
			name: "observed times stay",
			in:   automation.Record{Type: "message", Channel: automation.Channel{Login: "alpha"}, ReceivedAt: eventAt, EventAt: eventAt, TimeSource: "event"},
			want: automation.Record{SchemaVersion: 1, Type: "message", Source: "history", Channel: automation.Channel{Login: "alpha"}, ReceivedAt: eventAt, EventAt: eventAt, TimeSource: "event"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeObserved(tc.in, now)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("normalizeObserved accepted %+v", tc.in)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.SchemaVersion != tc.want.SchemaVersion || got.Source != tc.want.Source || got.Channel != tc.want.Channel ||
				!got.ReceivedAt.Equal(tc.want.ReceivedAt) || !got.EventAt.Equal(tc.want.EventAt) || got.TimeSource != tc.want.TimeSource || got.Cursor != nil {
				t.Fatalf("normalizeObserved = %+v, want %+v", got, tc.want)
			}
		})
	}
}
