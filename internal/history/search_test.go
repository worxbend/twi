package history

import (
	"strings"
	"testing"
	"time"
)

func TestParseSearchOrder(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		want    SearchOrder
		wantErr bool
	}{
		{name: "newest", want: SearchNewest},
		{name: "relevance", want: SearchRelevance},
		{name: "", wantErr: true},
		{name: "Newest", wantErr: true},
		{name: "oldest", wantErr: true},
	}
	for _, tc := range cases {
		got, err := ParseSearchOrder(tc.name)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("ParseSearchOrder(%q) = %v, %v; want %v, err=%v", tc.name, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestSearchQueryValidate(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	invalid := []struct {
		name  string
		query SearchQuery
	}{
		{"empty query", SearchQuery{Limit: 10}},
		{"whitespace query", SearchQuery{Query: " \t\n ", Limit: 10}},
		{"overlong query", SearchQuery{Query: strings.Repeat("a", MaxSearchQueryBytes+1), Limit: 10}},
		{"nul byte in query", SearchQuery{Query: "hello\x00world", Limit: 10}},
		{"blank author", SearchQuery{Query: "hello", Author: "  ", Limit: 10}},
		{"zero limit", SearchQuery{Query: "hello", Limit: 0}},
		{"negative limit", SearchQuery{Query: "hello", Limit: -1}},
		{"over limit", SearchQuery{Query: "hello", Limit: MaxSearchLimit + 1}},
		{"invalid order", SearchQuery{Query: "hello", Limit: 10, Order: SearchRelevance + 1}},
		{"until before since", SearchQuery{Query: "hello", Limit: 10, Since: at, Until: at.Add(-time.Nanosecond)}},
	}
	for _, tc := range invalid {
		if err := tc.query.Validate(); err == nil {
			t.Errorf("%s: Validate() = nil, want error", tc.name)
		}
	}

	valid := []SearchQuery{
		{Query: "hello", Limit: 1},
		{Query: strings.Repeat("a", MaxSearchQueryBytes), Limit: MaxSearchLimit},
		{Query: "hello", Prefix: true, Channels: []string{"alpha"}, Author: "alice", Since: at, Until: at, Order: SearchRelevance, Limit: 100},
		{Query: "hello", Until: at, Limit: 10},
		{Query: "hello", Since: at, Limit: 10},
	}
	for i, q := range valid {
		if err := q.Validate(); err != nil {
			t.Errorf("valid[%d]: Validate() = %v, want nil", i, err)
		}
	}
}
