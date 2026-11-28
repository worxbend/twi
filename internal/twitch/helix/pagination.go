package helix

import (
	"context"
	"errors"
	"maps"
	"net/url"
)

// ErrPaginationIncomplete reports that a cursor walk stopped before Twitch
// marked the list complete: the page budget ran out, a cursor repeated or was
// implausibly long, or a page carried no entries but another cursor.
var ErrPaginationIncomplete = errors.New("helix pagination stopped before the last page")

// maxCursorLength bounds an opaque Helix cursor. Real cursors are a few
// hundred bytes; a longer one is a broken or hostile peer, and following it
// would echo it back in every later request URL.
const maxCursorLength = 4096

// cursorPage is one decoded page of a Helix list response.
type cursorPage interface {
	// nextCursor returns the cursor to the following page, or "" on the last.
	nextCursor() string
	// empty reports whether the page carried no entries.
	empty() bool
}

// pageWalk describes one paginated Helix list.
type pageWalk struct {
	endpoint string
	// query is sent with every page; paginate adds the "after" cursor.
	query    url.Values
	labels   errorLabels
	maxPages int
}

// paginate reads walk's pages in order and hands each to visit, which
// returns true once it needs no more. It returns nil when visit is done or
// Twitch sends no further cursor, and ErrPaginationIncomplete when a guard
// stops the walk first. Both list walks in this package used to carry their
// own copy of this loop, and only one of them guarded against a cursor cycle.
func paginate[P cursorPage](ctx context.Context, t transport, walk pageWalk, visit func(P) bool) error {
	seen := make(map[string]bool)
	cursor := ""
	for range walk.maxPages {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := fetchPage[P](ctx, t, walk, cursor)
		if err != nil {
			return err
		}
		if visit(page) {
			return nil
		}
		next := page.nextCursor()
		if next == "" {
			return nil
		}
		if page.empty() || len(next) > maxCursorLength || seen[next] {
			return ErrPaginationIncomplete
		}
		seen[next] = true
		cursor = next
	}
	return ErrPaginationIncomplete
}

// fetchPage reads the page of walk that cursor points at; "" is the first.
func fetchPage[P any](ctx context.Context, t transport, walk pageWalk, cursor string) (P, error) {
	query := url.Values{}
	maps.Copy(query, walk.query)
	if cursor != "" {
		query.Set("after", cursor)
	}
	endpoint, err := queryURL(walk.endpoint, query)
	if err != nil {
		var empty P
		return empty, credentialSafeUserError("create Twitch "+walk.labels.subject+" request", err, t.token())
	}
	return getJSON[P](ctx, t, endpoint, walk.labels)
}
