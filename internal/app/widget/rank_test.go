package widget

import (
	"slices"
	"testing"
)

func TestMatchTiers(t *testing.T) {
	tests := []struct {
		name      string
		candidate string
		query     string
		want      MatchTier
	}{
		{name: "empty query matches everything equally", candidate: "PogChamp", query: "", want: MatchExact},
		{name: "blank query matches everything equally", candidate: "PogChamp", query: "   ", want: MatchExact},
		{name: "empty candidate fails non-empty query", candidate: "", query: "a", want: MatchNone},
		{name: "exact match ignores case", candidate: "Pog", query: "pog", want: MatchExact},
		{name: "prefix match", candidate: "PogChamp", query: "pog", want: MatchPrefix},
		{name: "word start after space", candidate: "Just Chatting", query: "chat", want: MatchWordStart},
		{name: "word start after underscore", candidate: "nova_dev", query: "dev", want: MatchWordStart},
		{name: "word start after hyphen", candidate: "tokyo-night", query: "night", want: MatchWordStart},
		{name: "word start at camelCase", candidate: "PogChamp", query: "champ", want: MatchWordStart},
		{name: "word start after earlier substring occurrence", candidate: "xfoo bar foo", query: "foo", want: MatchWordStart},
		{name: "substring inside word", candidate: "apogee", query: "pog", want: MatchSubstring},
		{name: "no match", candidate: "Kappa", query: "pog", want: MatchNone},
		{name: "query longer than candidate", candidate: "hi", query: "high", want: MatchNone},
		{name: "unicode exact", candidate: "Straße", query: "straße", want: MatchExact},
		{name: "unicode prefix", candidate: "日本語チャット", query: "日本", want: MatchPrefix},
		{name: "unicode word start after space", candidate: "hello 田中", query: "田中", want: MatchWordStart},
		{name: "unicode substring", candidate: "東京大阪", query: "京大", want: MatchSubstring},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Match(tt.candidate, tt.query); got != tt.want {
				t.Fatalf("Match(%q, %q) = %v, want %v", tt.candidate, tt.query, got, tt.want)
			}
		})
	}
}

func TestRankByOrdersTiersAndBreaksTiesStably(t *testing.T) {
	items := []string{
		"apogee",    // substring (1st)
		"super_pog", // word start (1st)
		"PogChamp",  // prefix (1st)
		"unmatched", // none
		"epilogue",  // none
		"unpogged",  // substring (2nd)
		"MegaPog",   // word start (2nd)
		"pog",       // exact (1st)
		"PogU",      // prefix (2nd)
		"POG",       // exact (2nd)
	}
	q := NewMatchQuery("pog")
	got := RankBy(items, func(s string) MatchTier { return q.Match(s) })
	want := []string{
		"pog", "POG", // exact, original order preserved
		"PogChamp", "PogU", // prefix, original order preserved
		"super_pog", "MegaPog", // word start, original order preserved
		"apogee", "unpogged", // substring, original order preserved
	}
	if !slices.Equal(got, want) {
		t.Fatalf("RankBy = %v, want %v", got, want)
	}
}

func TestRankStableByKeepsUnmatchedAtEndInOrder(t *testing.T) {
	items := []string{"Trust", "Chess", "Rusty Lake", "Art", "Super Rust", "Rust"}
	q := NewMatchQuery("rust")
	got := RankStableBy(items, func(s string) MatchTier { return q.Match(s) })
	want := []string{"Rust", "Rusty Lake", "Super Rust", "Trust", "Chess", "Art"}
	if !slices.Equal(got, want) {
		t.Fatalf("RankStableBy = %v, want %v", got, want)
	}
}

func TestMatchFieldsHandlesPrimarySecondaryAndMultiToken(t *testing.T) {
	if got := MatchFields("quit", []string{"Quit"}, []string{"exit"}); got != MatchExact {
		t.Fatalf("primary exact = %v, want MatchExact", got)
	}
	if got := MatchFields("exit", []string{"Quit"}, []string{"exit"}); got != MatchSubstring {
		t.Fatalf("secondary-only match = %v, want MatchSubstring", got)
	}
	if got := MatchFields("copy link", []string{"Copy message link"}, []string{"clipboard"}); got != MatchWordStart {
		t.Fatalf("multi-token word start = %v, want MatchWordStart", got)
	}
	if got := MatchFields("copy\u3000link", []string{"Copy message link"}, []string{"clipboard"}); got != MatchWordStart {
		t.Fatalf("multi-token with ideographic space = %v, want MatchWordStart", got)
	}
	if got := MatchFields("copy\tlink", []string{"Copy message link"}, []string{"clipboard"}); got != MatchWordStart {
		t.Fatalf("multi-token with tab = %v, want MatchWordStart", got)
	}
	if got := MatchFields("copy missing", []string{"Copy message link"}, []string{"clipboard"}); got != MatchNone {
		t.Fatalf("multi-token with missing word = %v, want MatchNone", got)
	}
}

func TestMatchASCIIZeroAlloc(t *testing.T) {
	q := NewMatchQuery("dev")
	if allocs := testing.AllocsPerRun(100, func() {
		_ = q.MatchAny("nova_dev", "NovaDev")
	}); allocs != 0 {
		t.Fatalf("ASCII MatchAny allocs = %v, want 0", allocs)
	}
}
