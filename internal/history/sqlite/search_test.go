package sqlite

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/worxbend/twi/internal/automation"
	"github.com/worxbend/twi/internal/history"
)

func searchMsg(channel, id, author, text string, receivedAt time.Time) automation.Record {
	r := message(channel, id, receivedAt)
	r.Author = automation.Author{ID: "id-" + author, Login: author}
	r.Text = text
	return r
}

func recordIDs(rows []history.StoredRecord) []string {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.Record.ID
	}
	return ids
}

func TestSearchPrefixAndExactMatch(t *testing.T) {
	t.Parallel()
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	appendRecords(t, s, []automation.Record{
		searchMsg("alpha", "1", "alice", "hello world", at),
		searchMsg("alpha", "2", "alice", "hello work", at.Add(time.Second)),
		searchMsg("alpha", "3", "alice", "helloworld", at.Add(2*time.Second)),
		searchMsg("alpha", "4", "alice", "hello there", at.Add(3*time.Second)),
		searchMsg("alpha", "5", "alice", "speedrunner wins", at.Add(4*time.Second)),
	})

	cases := []struct {
		name   string
		query  history.SearchQuery
		wantID []string
	}{
		{"exact phrase omits prefix", history.SearchQuery{Query: "hello wor", Limit: 10}, nil},
		{"exact word omits prefix", history.SearchQuery{Query: "speedrun", Limit: 10}, nil},
		{"multi-word prefix", history.SearchQuery{Query: "hello wor", Prefix: true, Limit: 10}, []string{"2", "1"}},
		{"single-word prefix", history.SearchQuery{Query: "hello", Prefix: true, Limit: 10}, []string{"4", "3", "2", "1"}},
		{"speedrun prefix", history.SearchQuery{Query: "speedrun", Prefix: true, Limit: 10}, []string{"5"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Search(ctx, tc.query)
			if err != nil || !slices.Equal(recordIDs(got), tc.wantID) {
				t.Fatalf("got %v, err=%v; want %v", recordIDs(got), err, tc.wantID)
			}
		})
	}
}

func TestSearchFiltersOnReceivedTimeAuthorAndCombinations(t *testing.T) {
	t.Parallel()
	s := fixture(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// Skew EventAt far from ReceivedAt to prove --since/--until filter on received_at.
	farPast := base.Add(-24 * time.Hour)
	records := []automation.Record{
		searchMsg("alpha", "1", "alice", "speedrun one", base),
		searchMsg("alpha", "2", "bob", "speedrunner two", base.Add(10*time.Second)),
		searchMsg("beta", "3", "alice", "speedrun three", base.Add(20*time.Second)),
		searchMsg("alpha", "4", "alice", "speedrun speedrun four", base.Add(30*time.Second)),
		searchMsg("alpha", "5", "alice", "speedrun five", base.Add(40*time.Second)),
	}
	for i := range records {
		records[i].EventAt = farPast
	}
	appendRecords(t, s, records)

	cases := []struct {
		name   string
		query  history.SearchQuery
		wantID []string
	}{
		{"half-open since/until", history.SearchQuery{Query: "speedrun", Prefix: true, Since: base.Add(10 * time.Second), Until: base.Add(40 * time.Second), Limit: 10}, []string{"4", "3", "2"}},
		{"until only", history.SearchQuery{Query: "speedrun", Prefix: true, Until: base.Add(20 * time.Second), Limit: 10}, []string{"2", "1"}},
		{"empty equal window", history.SearchQuery{Query: "speedrun", Prefix: true, Since: base.Add(20 * time.Second), Until: base.Add(20 * time.Second), Limit: 10}, nil},
		{"author across channels", history.SearchQuery{Query: "speedrun", Prefix: true, Author: "bob", Limit: 10}, []string{"2"}},
		{"combined relevance", history.SearchQuery{Query: "speedrun", Prefix: true, Channels: []string{"alpha"}, Author: "alice", Since: base, Until: base.Add(45 * time.Second), Order: history.SearchRelevance, Limit: 10}, []string{"4", "5", "1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Search(ctx, tc.query)
			if err != nil || !slices.Equal(recordIDs(got), tc.wantID) {
				t.Fatalf("got %v, err=%v; want %v", recordIDs(got), err, tc.wantID)
			}
		})
	}
}

func TestSearchRelevanceOrdersByBM25AndBreaksTiesNewestFirst(t *testing.T) {
	t.Parallel()
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	appendRecords(t, s, []automation.Record{
		searchMsg("alpha", "long", "alice", "one mention of target in a very long chat message with many filler words", at),
		searchMsg("alpha", "tie-old", "alice", "target target", at.Add(time.Second)),
		searchMsg("alpha", "best", "alice", "target target target", at.Add(2*time.Second)),
		searchMsg("alpha", "tie-new", "alice", "target target", at.Add(3*time.Second)),
	})

	got, err := s.Search(ctx, history.SearchQuery{Query: "target", Order: history.SearchRelevance, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"best", "tie-new", "tie-old", "long"}
	if !slices.Equal(recordIDs(got), want) {
		t.Fatalf("relevance order = %v, want %v", recordIDs(got), want)
	}
}

var ftsInjectionCases = []struct {
	name   string
	query  string
	prefix bool
	want   []string
}{
	{"OR operator literal", "hello OR gamma", false, nil},
	{"OR operator prefix", "hello OR gamma", true, nil},
	{"literal OR matches only literal row", "literal OR literal", false, []string{"7"}},
	{"NEAR operator literal", "NEAR(alpha gamma)", false, nil},
	{"NEAR operator prefix", "NEAR(alpha gamma)", true, nil},
	{"literal NEAR matches only literal row", "literal NEAR literal", false, []string{"6"}},
	{"minus operator literal", "hello -world", false, []string{"1"}},
	{"minus operator prefix", "hello -wor", true, []string{"1"}},
	{"colon column filter", "text:hello", false, nil},
	{"colon unindexed column filter", "channel:alpha", false, nil},
	{"braced column filter", "{text}: hello", false, nil},
	{"star without prefix does not expand", "hello*", false, []string{"2", "1"}},
	{"star inside word without prefix", "hel*", false, nil},
	{"star with prefix expands quoted text", "hel", true, []string{"3", "2", "1"}},
	{"embedded quotes match literal", `quoted "word"`, false, []string{"5"}},
	{"embedded quotes with prefix", `quoted "wor`, true, []string{"5"}},
	// In unicode61, quotes and * are separators, so `" OR *` tokenizes to the
	// literal word "OR" (matching only row 7) rather than acting as OR/* operators.
	{"quote breakout OR star", `" OR *`, false, []string{"7"}},
	{"quote breakout OR star prefix", `" OR *`, true, []string{"7"}},
	{"quote breakout OR alpha", `" OR alpha`, false, nil},
	{"quote breakout OR alpha prefix", `" OR alpha`, true, nil},
	{"only quotes", `""`, false, nil},
	{"only quotes prefix", `""`, true, nil},
	{"only dashes", "---", false, nil},
	{"only dashes prefix", "---", true, nil},
	{"only colons", ":::", false, nil},
	{"only colons prefix", ":::", true, nil},
	{"only stars", "***", false, nil},
	{"only stars prefix", "***", true, nil},
}

func TestSearchPreventsFTS5OperatorInjection(t *testing.T) {
	t.Parallel()
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	appendRecords(t, s, []automation.Record{
		searchMsg("alpha", "1", "alice", "hello world", at),
		searchMsg("alpha", "2", "alice", "hello there", at.Add(time.Second)),
		searchMsg("alpha", "3", "alice", "helloworld", at.Add(2*time.Second)),
		searchMsg("alpha", "4", "alice", "alpha beta gamma", at.Add(3*time.Second)),
		searchMsg("alpha", "5", "alice", `quoted "word" here`, at.Add(4*time.Second)),
		searchMsg("alpha", "6", "alice", "literal NEAR literal", at.Add(5*time.Second)),
		searchMsg("alpha", "7", "alice", "literal OR literal", at.Add(6*time.Second)),
	})

	for _, tc := range ftsInjectionCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Search(ctx, history.SearchQuery{Query: tc.query, Prefix: tc.prefix, Limit: 10})
			if err != nil {
				t.Fatalf("Search(%q, prefix=%v) error = %v", tc.query, tc.prefix, err)
			}
			if !slices.Equal(recordIDs(got), tc.want) {
				t.Fatalf("Search(%q, prefix=%v) = %v, want %v", tc.query, tc.prefix, recordIDs(got), tc.want)
			}
		})
	}
}

func TestSearchAuthorOnLegacySchema6And7ReadOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, version := range []int{6, 7} {
		t.Run("schema_"+string(rune('0'+version)), func(t *testing.T) {
			path := schemaFixture(t, version)
			store, err := OpenContext(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()

			// schema_v6.sql / schema_v7.sql row 12 has author.login="carol" and text="reply text".
			got, err := store.Search(ctx, history.SearchQuery{Query: "reply", Prefix: true, Author: "carol", Limit: 10})
			if err != nil {
				t.Fatalf("schema %d author search error: %v", version, err)
			}
			if !slices.Equal(recordIDs(got), []string{"m3"}) {
				t.Fatalf("schema %d author=carol got %v, want [m3]", version, recordIDs(got))
			}

			none, err := store.Search(ctx, history.SearchQuery{Query: "reply", Author: "nobody", Limit: 10})
			if err != nil || len(none) != 0 {
				t.Fatalf("schema %d author=nobody got %v, err=%v; want empty", version, recordIDs(none), err)
			}
		})
	}
}

func TestSearchModerationHonouredWithFiltersAndRelevance(t *testing.T) {
	t.Parallel()
	s := fixture(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	appendRecords(t, s, []automation.Record{
		searchMsg("alpha", "1", "alice", "speedrun speedrun", at),
		searchMsg("alpha", "2", "alice", "speedrun", at.Add(time.Second)),
	})
	appendRecords(t, s, []automation.Record{
		{Type: "message_deleted", Channel: automation.Channel{ID: "alpha", Login: "alpha"}, TargetMessageID: "1", EventAt: at, ReceivedAt: at.Add(2 * time.Second)},
	})
	got, err := s.Search(ctx, history.SearchQuery{
		Query: "speed", Prefix: true, Author: "alice",
		Since: at.Add(-time.Second), Until: at.Add(5 * time.Second),
		Order: history.SearchRelevance, Limit: 10,
	})
	if err != nil || !slices.Equal(recordIDs(got), []string{"2"}) {
		t.Fatalf("moderated search = %v, err=%v; want [2]", recordIDs(got), err)
	}
}
