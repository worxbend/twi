# Automation schemas

JSONL records use explicit schema version 1 DTOs. Each object ends with LF.
Output consumers should tolerate additive unknown fields. Strict producer input
rejects unknown fields; it takes `channel`, `text` (required),
`reply_to_message_id`, `client_id`, and `action`, a boolean that sends the
record as an IRC `/me` action and needs `twi produce --transport irc`. A
missing input channel is permitted only when one channel default was
explicitly supplied.

Producer input decoding is more lenient today than its schema, whose
`additionalProperties: false` admits only the exact key names. twi also
accepts a key that matches a name only when case is ignored (`TEXT` sets
`text`), and keeps the last value of a repeated key (`{"text":"a","text":"b"}`
sends `b`). A schema validator does not catch the repeat: JSON leaves repeated
names undefined, and a parser that keeps the first value validates a different
record than the one twi sends. twi sends such a record unchanged and writes a
`deprecated_input` diagnostic for it. A later minor release will reject
non-canonical key names and duplicate keys as invalid input.

A diagnostic has no severity field. Some are warnings after which the command
carries on, such as `deprecated_input`, or `capture_gap` under
`consume --allow-partial`; the exit status says whether the command failed.

- [Events/messages](event-v1.schema.json)
- [Send results](send-result-v1.schema.json)
- [Diagnostics](diagnostic-v1.schema.json)
- [History status](history-status-v1.schema.json)
- [History prune](history-prune-v1.schema.json)
- [History session](history-session-v1.schema.json)
- [History backup](history-backup-v1.schema.json)
- [Producer input](producer-input-v1.schema.json)
- [Example records](fixtures.jsonl)

IDs are strings. Live cursors are null. Local sequence/store cursor, Twitch
message ID, EventSub delivery ID, and producer correlation ID are distinct.
Receipts omit input text. Optional source-channel/source-message fields describe
shared-chat observation separately from the observed channel.
