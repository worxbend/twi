package history

import (
	"context"

	"github.com/worxbend/twi/internal/automation"
)

// erasedNoticeSQL counts a channel's deleted user notices with a legacy
// identity, at or after an event time, from one author or from no author.
// Schema 8's event_deleted_notice index bounds it to the channel's deleted
// notices from that time on.
var erasedNoticeSQL = "SELECT count(*) FROM events e WHERE channel=? AND kind='user_notice' AND deleted=1 AND " + legacyNoticeIdentitySQL(eventAlias) + " AND event_at>=? AND (json_extract(payload,'$.author.id')=? AND json_extract(payload,'$.author.id')<>'' OR json_extract(payload,'$.author.login')=? AND json_extract(payload,'$.author.login')<>'' OR COALESCE(json_extract(payload,'$.author.id'),'')='' AND COALESCE(json_extract(payload,'$.author.login'),'')='')"

// noticeErased reports whether a stored deleted legacy notice erases user
// notice r: same channel and author, or no author, at or after r's event time.
func (l moderationLookup) noticeErased(ctx context.Context, r automation.Record) (bool, error) {
	var n int
	if e := l.tx.QueryRowContext(ctx, erasedNoticeSQL, r.Channel.Login, r.EventAt.UnixNano(), r.Author.ID, r.Author.Login).Scan(&n); e != nil {
		return false, e
	}
	return n > 0, nil
}
