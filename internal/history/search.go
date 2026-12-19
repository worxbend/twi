package history

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Search bounds shared by the CLI and storage adapters.
const (
	MaxSearchQueryBytes = 4096
	MaxSearchLimit      = 1000
)

// SearchOrder selects the order in which Search returns matching messages.
type SearchOrder uint8

const (
	// SearchNewest returns matches newest first by sequence; it is the zero value.
	SearchNewest SearchOrder = iota
	// SearchRelevance orders matches by FTS5 BM25 relevance, newest first on ties.
	SearchRelevance
)

// ParseSearchOrder reads a --order value: "newest" or "relevance".
func ParseSearchOrder(name string) (SearchOrder, error) {
	switch name {
	case "newest":
		return SearchNewest, nil
	case "relevance":
		return SearchRelevance, nil
	}
	return SearchNewest, errors.New("order must be newest or relevance")
}

// SearchQuery selects retained, visible messages matching Query. Channels
// restricts to those canonical channel logins (any when empty), Author to one
// canonical author login (any when empty), and Since/Until to a half-open
// received_at window [Since, Until) (unbounded where zero). Prefix turns the
// quoted phrase into an FTS5 prefix query ("phrase"*). Limit is 1 to
// MaxSearchLimit.
type SearchQuery struct {
	Query    string
	Prefix   bool
	Channels []string
	Author   string
	Since    time.Time
	Until    time.Time
	Order    SearchOrder
	Limit    int
}

// Validate rejects a search selection no store can answer.
func (q SearchQuery) Validate() error {
	if strings.TrimSpace(q.Query) == "" || len(q.Query) > MaxSearchQueryBytes {
		return errors.New("search requires a non-empty query up to 4096 bytes")
	}
	if strings.ContainsRune(q.Query, 0) {
		return errors.New("search query must not contain NUL bytes")
	}
	if q.Author != "" && strings.TrimSpace(q.Author) == "" {
		return errors.New("author must not be blank")
	}
	if q.Limit < 1 || q.Limit > MaxSearchLimit {
		return errors.New("search limit must be between 1 and 1000")
	}
	if q.Order != SearchNewest && q.Order != SearchRelevance {
		return errors.New("invalid search order")
	}
	if !q.Since.IsZero() && !q.Until.IsZero() && q.Until.Before(q.Since) {
		return errors.New("until must not be before since")
	}
	return nil
}

// Searcher searches retained, visible message bodies.
type Searcher interface {
	Search(ctx context.Context, q SearchQuery) ([]StoredRecord, error)
}
