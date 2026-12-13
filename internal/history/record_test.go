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
			got, err := NormalizeObserved(tc.in, now)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeObserved accepted %+v", tc.in)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.SchemaVersion != tc.want.SchemaVersion || got.Source != tc.want.Source || got.Channel != tc.want.Channel ||
				!got.ReceivedAt.Equal(tc.want.ReceivedAt) || !got.EventAt.Equal(tc.want.EventAt) || got.TimeSource != tc.want.TimeSource || got.Cursor != nil {
				t.Fatalf("NormalizeObserved = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRedactAndRedactReplyDoNotMutateCallerReply(t *testing.T) {
	orig := &automation.Reply{ParentID: "p1", AuthorLogin: "parent", Text: "secret"}
	r := automation.Record{Text: "body", Reply: orig}
	RedactReply(&r)
	if orig.Text != "secret" || r.Reply == orig || r.Reply.Text != "" || r.Reply.ParentID != "p1" || r.Reply.AuthorLogin != "parent" {
		t.Fatalf("RedactReply mutated caller reply: orig=%+v got=%+v", orig, r.Reply)
	}
	r2 := automation.Record{Text: "body", SystemText: "sys", Reply: orig}
	Redact(&r2)
	if orig.Text != "secret" || r2.Reply == orig || r2.Reply.Text != "" || r2.Text != "" || r2.SystemText != "" {
		t.Fatalf("Redact mutated caller reply: orig=%+v got=%+v", orig, r2)
	}
	var noReply automation.Record
	RedactReply(&noReply)
	if noReply.Reply != nil {
		t.Fatalf("RedactReply allocated Reply for nil: %+v", noReply.Reply)
	}
}
