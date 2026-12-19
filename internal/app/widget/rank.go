package widget

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MatchTier ranks how strongly a candidate matches a typed query.
// Higher tiers sort ahead of lower ones; MatchNone excludes the candidate.
type MatchTier int

const (
	MatchNone      MatchTier = iota
	MatchSubstring           // query appears inside candidate
	MatchWordStart           // query starts at a word boundary inside candidate
	MatchPrefix              // candidate starts with query
	MatchExact               // candidate equals query (case-insensitively)
)

// MatchQuery is a normalized search query ready to score many candidates
// without re-lowercasing the query on every item.
type MatchQuery struct {
	lower string
	ascii bool
}

// NewMatchQuery trims and lowercases raw for repeated matching.
func NewMatchQuery(raw string) MatchQuery {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return MatchQuery{lower: lower, ascii: isASCII(lower)}
}

// Empty reports whether the normalized query is blank.
func (q MatchQuery) Empty() bool {
	return q.lower == ""
}

// Match scores candidate against raw: exact > prefix > word start > substring.
// An empty query matches every candidate equally at MatchExact.
func Match(candidate, raw string) MatchTier {
	return NewMatchQuery(raw).Match(candidate)
}

// Match scores candidate against q. ASCII candidates and queries allocate
// nothing and preserve original casing for camelCase word-start detection.
func (q MatchQuery) Match(candidate string) MatchTier {
	if q.lower == "" {
		return MatchExact
	}
	if candidate == "" {
		return MatchNone
	}
	if q.ascii && isASCII(candidate) {
		return matchASCII(candidate, q.lower)
	}
	return matchUnicode(candidate, q.lower)
}

// MatchAny returns the strongest MatchTier across candidates.
func (q MatchQuery) MatchAny(candidates ...string) MatchTier {
	best := MatchNone
	for _, candidate := range candidates {
		if tier := q.Match(candidate); tier > best {
			best = tier
			if best == MatchExact {
				return best
			}
		}
	}
	return best
}

// MatchFields scores a single- or multi-word query against primary fields
// (such as a command title or channel name) and secondary metadata (such as
// keywords or shortcuts). Full-query matches against primary fields use all
// four tiers; secondary matches are capped at MatchSubstring so title matches
// always outrank keyword-only hits. Multi-word queries require every token to
// match at least one field and score by the weakest token's tier.
func MatchFields(raw string, primary, secondary []string) MatchTier {
	q := NewMatchQuery(raw)
	if q.Empty() {
		return MatchExact
	}
	if tier := q.MatchAny(primary...); tier > MatchNone {
		return tier
	}
	if !strings.ContainsFunc(q.lower, unicode.IsSpace) {
		if q.MatchAny(secondary...) > MatchNone {
			return MatchSubstring
		}
		return MatchNone
	}
	best := MatchExact
	for token := range strings.FieldsSeq(q.lower) {
		tq := MatchQuery{lower: token, ascii: q.ascii}
		tier := tq.MatchAny(primary...)
		if tier == MatchNone && tq.MatchAny(secondary...) > MatchNone {
			tier = MatchSubstring
		}
		if tier == MatchNone {
			return MatchNone
		}
		if tier < best {
			best = tier
		}
	}
	return best
}

// RankBy filters items to those with score(item) > MatchNone and orders them
// from highest MatchTier to lowest, preserving the original order on ties.
func RankBy[T any](items []T, score func(T) MatchTier) []T {
	return rankBuckets(items, score, false)
}

// RankStableBy orders items from highest MatchTier to lowest while keeping
// unmatched items (MatchNone) at the end in their original order.
func RankStableBy[T any](items []T, score func(T) MatchTier) []T {
	return rankBuckets(items, score, true)
}

func rankBuckets[T any](items []T, score func(T) MatchTier, keepUnmatched bool) []T {
	var buckets [MatchExact + 1][]T
	total := 0
	for _, item := range items {
		tier := clampTier(score(item))
		if tier == MatchNone && !keepUnmatched {
			continue
		}
		buckets[tier] = append(buckets[tier], item)
		total++
	}
	if total == 0 {
		return nil
	}
	floor := MatchSubstring
	if keepUnmatched {
		floor = MatchNone
	}
	out := make([]T, 0, total)
	for tier := MatchExact; tier >= floor; tier-- {
		out = append(out, buckets[tier]...)
	}
	return out
}

func clampTier(tier MatchTier) MatchTier {
	if tier < MatchNone {
		return MatchNone
	}
	if tier > MatchExact {
		return MatchExact
	}
	return tier
}

func matchASCII(candidate, queryLower string) MatchTier {
	n, m := len(queryLower), len(candidate)
	if n > m {
		return MatchNone
	}
	if n == m {
		if asciiEqualFold(candidate, queryLower) {
			return MatchExact
		}
		return MatchNone
	}
	if asciiEqualFold(candidate[:n], queryLower) {
		return MatchPrefix
	}
	found := false
	for i := 1; i <= m-n; i++ {
		if asciiEqualFold(candidate[i:i+n], queryLower) {
			if isASCIIWordStart(candidate[i-1], candidate[i]) {
				return MatchWordStart
			}
			found = true
		}
	}
	if found {
		return MatchSubstring
	}
	return MatchNone
}

func matchUnicode(candidate, queryLower string) MatchTier {
	candLower := strings.ToLower(candidate)
	if candLower == queryLower {
		return MatchExact
	}
	if strings.HasPrefix(candLower, queryLower) {
		return MatchPrefix
	}
	found := false
	for offset := 1; offset < len(candLower); {
		idx := strings.Index(candLower[offset:], queryLower)
		if idx < 0 {
			break
		}
		pos := offset + idx
		if isUnicodeWordStart(candLower, candidate, pos) {
			return MatchWordStart
		}
		found = true
		_, size := utf8.DecodeRuneInString(candLower[pos:])
		offset = pos + max(size, 1)
	}
	if found {
		return MatchSubstring
	}
	return MatchNone
}

func isUnicodeWordStart(candLower, original string, pos int) bool {
	prev, _ := utf8.DecodeLastRuneInString(candLower[:pos])
	if !unicode.IsLetter(prev) && !unicode.IsDigit(prev) {
		return true
	}
	if len(candLower) == len(original) {
		origPrev, _ := utf8.DecodeLastRuneInString(original[:pos])
		origCur, _ := utf8.DecodeRuneInString(original[pos:])
		if (unicode.IsLower(origPrev) || unicode.IsDigit(origPrev)) && unicode.IsUpper(origCur) {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func asciiEqualFold(s, lower string) bool {
	for i := range len(lower) {
		b := s[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if b != lower[i] {
			return false
		}
	}
	return true
}

func isASCIIWordStart(prev, cur byte) bool {
	if !isASCIIAlnum(prev) {
		return true
	}
	return ((prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9')) && cur >= 'A' && cur <= 'Z'
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
