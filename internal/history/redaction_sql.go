package history

import "strings"

// sqlAlias names the events row a redaction fragment tests. The fragments
// splice it into SQL text, so only these constants are valid.
type sqlAlias string

const (
	eventAlias  sqlAlias = "e"
	parentAlias sqlAlias = "parent"
	erasedAlias sqlAlias = "erased"
)

// bind fills each {a} placeholder of template with the alias.
func (a sqlAlias) bind(template string) string {
	return strings.NewReplacer("{a}", string(a)).Replace(template)
}

// Some early schema6 notification rows used the notification subtype as ID.
// A channel deletion cannot be matched back to those rows reliably. Prefer a
// conservative tombstone over replaying content that may have been removed.
const legacyNoticeIdentityTemplate = `({a}.message_id='' OR {a}.message_id=json_extract({a}.payload,'$.reason') OR {a}.message_id IN ('sub','resub','subgift','anonsubgift','submysterygift','anonsubmysterygift','giftpaidupgrade','anongiftpaidupgrade','rewardgift','raid','unraid','ritual','bitsbadgetier','primepaidupgrade','standardpayforward','communitypayforward','announcement','charity_donation','pay_it_forward'))`

// legacyNoticeIdentitySQL tests whether the events row a has a legacy notice identity.
func legacyNoticeIdentitySQL(a sqlAlias) string { return a.bind(legacyNoticeIdentityTemplate) }

// effectiveDeletedTemplate tests whether moderation removed the {a} row:
// it is deleted, tombstoned, behind a boundary or user clear, or a legacy
// notice a deletion may have named.
const effectiveDeletedTemplate = `({a}.deleted=1 OR ({a}.kind IN ('message','user_notice') AND (
 EXISTS(SELECT 1 FROM tombstones t WHERE t.channel={a}.channel AND t.message_id={a}.message_id)
 OR EXISTS(SELECT 1 FROM moderation_boundaries b WHERE b.channel={a}.channel AND b.before_at>={a}.event_at AND (b.user_id='' AND b.user_login='' OR b.user_id=json_extract({a}.payload,'$.author.id') AND b.user_id<>'' OR b.user_login=json_extract({a}.payload,'$.author.login') AND b.user_login<>''))
 OR EXISTS(SELECT 1 FROM events cleared WHERE cleared.channel={a}.channel AND cleared.kind='user_messages_cleared' AND cleared.event_at>={a}.event_at AND (json_extract(cleared.payload,'$.target_user_id')<>'' AND json_extract(cleared.payload,'$.target_user_id')=json_extract({a}.payload,'$.author.id') OR COALESCE(json_extract(cleared.payload,'$.target_user_id'),'')='' AND json_extract(cleared.payload,'$.author.login')<>'' AND json_extract(cleared.payload,'$.author.login')=json_extract({a}.payload,'$.author.login')))
 OR ({a}.kind='user_notice' AND ` + legacyNoticeIdentityTemplate + ` AND EXISTS(SELECT 1 FROM tombstones t WHERE t.channel={a}.channel AND (t.deleted_at=0 OR t.deleted_at>={a}.event_at)))
 )))`

// effectiveDeletedSQL tests whether moderation removed the events row a.
func effectiveDeletedSQL(a sqlAlias) string { return a.bind(effectiveDeletedTemplate) }

// replyRedactionSQL tests whether the reply preview of events row e must be
// blanked: its parent is removed, or may have been removed unseen.
func replyRedactionSQL() string {
	return `(json_type(e.payload,'$.reply')='object' AND (
 EXISTS(SELECT 1 FROM tombstones t WHERE t.channel=e.channel AND t.message_id=json_extract(e.payload,'$.reply.parent_id'))
 OR EXISTS(SELECT 1 FROM events parent WHERE parent.channel=e.channel AND parent.message_id=json_extract(e.payload,'$.reply.parent_id') AND ` + effectiveDeletedSQL(parentAlias) + `)
 OR (NOT EXISTS(SELECT 1 FROM events parent WHERE parent.channel=e.channel AND parent.message_id=json_extract(e.payload,'$.reply.parent_id')) AND (EXISTS(SELECT 1 FROM moderation_boundaries b WHERE b.channel=e.channel) OR EXISTS(SELECT 1 FROM events cleared WHERE cleared.channel=e.channel AND cleared.kind='user_messages_cleared') OR EXISTS(SELECT 1 FROM events erased WHERE erased.channel=e.channel AND erased.kind='user_notice' AND ` + legacyNoticeIdentitySQL(erasedAlias) + ` AND ` + effectiveDeletedSQL(erasedAlias) + `)))
 ))`
}

func (s *Store) protectedPayloadColumns() string {
	if s.schema >= schemaRedactionPersisted {
		return "e.seq,e.payload,e.deleted,0 AS reply_deleted"
	}
	return "e.seq,e.payload," + effectiveDeletedSQL(eventAlias) + " AS deleted," + replyRedactionSQL() + " AS reply_deleted"
}

func (s *Store) visibleMessageSQL() string {
	if s.schema >= schemaRedactionPersisted {
		return "kind='message' AND deleted=0"
	}
	return "kind='message' AND NOT " + effectiveDeletedSQL(eventAlias)
}
