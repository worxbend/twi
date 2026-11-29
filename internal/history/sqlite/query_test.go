package sqlite

import (
	"context"
	"github.com/worxbend/twi/internal/history"
	"testing"
	"time"
)

func TestParseTimeField(t *testing.T) {
	cases := []struct {
		name    string
		want    history.TimeField
		wantErr bool
	}{
		{name: "event", want: history.TimeEvent},
		{name: "received", want: history.TimeReceived},
		{name: "", wantErr: true},
		{name: "Event", wantErr: true},
		{name: "bogus", wantErr: true},
	}
	for _, tc := range cases {
		got, err := history.ParseTimeField(tc.name)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ParseTimeField(%q) = %v, %v; want %v, error %v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

// invalidQueries are selections no store can answer (DATA-012). Each must
// fail validation, never reach SQLite or fall back to a default.
func invalidQueries(at time.Time) []struct {
	name, want string
	query      history.Query
} {
	return []struct {
		name, want string
		query      history.Query
	}{
		{"channel starts without channels", "channel starts require explicit channels", history.Query{ChannelStarts: map[string]int64{"alpha": 1}}},
		{"unknown time field", "invalid time field", history.Query{Channels: []string{"alpha"}, Since: at, TimeField: history.TimeReceived + 1}},
		{"negative last", "last must not be negative", history.Query{Channels: []string{"alpha"}, Last: -1}},
		{"until before since", "until must not be before since", history.Query{Channels: []string{"alpha"}, Since: at, Until: at.Add(-time.Second)}},
	}
}

func TestQueryValidateRejectsInvalidSelections(t *testing.T) {
	at := time.Now().UTC()
	for _, tc := range invalidQueries(at) {
		if err := tc.query.Validate(); err == nil || err.Error() != tc.want {
			t.Errorf("%s: Validate() = %v, want %q", tc.name, err, tc.want)
		}
	}
	valid := history.Query{Channels: []string{"alpha"}, Since: at, Until: at, ChannelStarts: map[string]int64{"alpha": 1}, TimeField: history.TimeReceived}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate() = %v for a valid selection", err)
	}
}

func TestStoreEntryPointsValidateQueries(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	at := time.Now().UTC()
	if _, _, err := s.Append(ctx, message("alpha", "m1", at)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range invalidQueries(at) {
		if _, _, err := s.ReadThrough(ctx, tc.query, 0, 1, 10); err == nil || err.Error() != tc.want {
			t.Errorf("ReadThrough %s: %v, want %q", tc.name, err, tc.want)
		}
		if err := s.CheckRetention(ctx, tc.query); err == nil || err.Error() != tc.want {
			t.Errorf("CheckRetention %s: %v, want %q", tc.name, err, tc.want)
		}
		if tc.query.Last != 0 || len(tc.query.Channels) == 0 {
			continue // TailBoundary's own check rejects these first
		}
		tail := tc.query
		tail.Last = 1
		if _, err := s.TailBoundary(ctx, tail); err == nil || err.Error() != tc.want {
			t.Errorf("TailBoundary %s: %v, want %q", tc.name, err, tc.want)
		}
	}
}
