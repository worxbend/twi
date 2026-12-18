# Glossary

The ubiquitous language of `twi`, one section per bounded context from
[ADR 0011](adr/0011-bounded-contexts-and-layering.md). Inside a context, one
term has one meaning. Across contexts the same word may mean different things;
translate at the boundary.

The "Code" column names the type that carries the term. Some types do not
exist yet; the task id in parentheses introduces them. The "Avoid" column lists
synonyms found in the code today. Rename them when a change touches that code,
not as a sweep.

## Chat context

| Term | Meaning | Code | Avoid / replace |
| --- | --- | --- | --- |
| Channel | A Twitch chat room, identified by its canonical login (lowercase, no `#`). Validated by `twitch.ParseChannel`. | `twitch.Channel`, `twitch.ChannelKey` | bare `string` at application boundaries; "room" except for ROOMSTATE |
| Login | The canonical lowercase account name. Used as key. | `ChatMessage.AuthorLogin` | using display name as key |
| Display name | Presentation name; may be localized; never a key. | `ChatMessage.DisplayName` | |
| Author key | Login, else user ID, else display name, trimmed. The case is kept; compare keys with `strings.EqualFold`. | `ChatMessage.AuthorKey()` (T-084) | `chatAuthorGroupKey`, ad hoc `normalizeChannelName` copies |
| Event | A normalized inbound occurrence from any transport. | `twitch.Event` | "raw event" for normalized events |
| Chat message | A user-authored PRIVMSG or notification body. | `twitch.ChatMessage` | |
| User notice | A system-generated message (sub, raid, gift). | `twitch.UserNotice` | |
| Moderation | Ban, timeout, delete, clear. | `twitch.ModerationEvent` | |
| Join / Part | Enter / leave a channel. | `Join`, `Part` | `Depart`, `close`, `PartChannel` |
| Session | One connected transport instance with its joined channels. | `chatservice.Session`, `irc.managedSession` | "client" for a session |
| Reader | The `chatservice` port that yields events from a transport. | `chatservice.Reader` | |
| Source | What the TUI consumes: events plus connection state for its channels. | `livechat.Source` (T-095; was `app.ChatSource`) | `ChatClient`, `LiveChatClient` |
| Sender | What the TUI uses to send a message. | `livechat.Sender` (T-095) | |
| Connection state | Per-channel transport health shown to the user. | `livechat.ConnectionState` (T-095) | |
| Drop | An event discarded because a consumer buffer was full. Counted, never silent. | `EventDropCounter` | "lost" for UI drops |
| Transport | `irc`, `eventsub` or `helix`. | `automation.Transport` (T-081) | bare string literals |
| Reconnect | Replace a failed session. Owned by `chatservice` only. | `chatservice.Service` | IRC-local reconnect loops |

## Recording / History context

| Term | Meaning | Code | Avoid / replace |
| --- | --- | --- | --- |
| Capture | One recorder session writing events for a set of channels. | `history.BeginCapture` / `capture.Recorder` (T-097) | |
| Coverage | The time interval for which a channel's events are known complete. | `history` coverage rows | |
| Gap | A recorded interval of known loss, with a reason. | `history.Gap`, `chatservice.GapReason` (T-080) | ambiguous `Lost` vs `Loss`: `Lost` means capture ended for a channel; `Loss` means counted loss inside coverage |
| Gap reason | Typed cause: `upstream_overflow`, `authorization_failed`, `disconnected`, `reconnecting`. | `chatservice.GapReason` (T-080) | bare string literals |
| Overflow | Upstream buffer overflow. Produces a gap; does not end coverage (decided in T-096). | | |
| Cursor | Opaque resume token `store-uuid:seq` ([ADR 0008](adr/0008-local-history-coverage-cursors.md)). | `history.Position` (T-101) | |
| Checkpoint | A cursor persisted to a file by a consumer. | `history.Checkpoint` (`history/checkpoint.go`) | |
| Retention | Age and size policy enforced by Prune. | `history.Retention` | |
| Stored record | One persisted row: sequence plus published record. | `history.StoredRecord` (T-100) | `automation.Record.Sequence` |
| Replay | Snapshot, then optional follow, over stored records. | `history/replay.Replayer` (T-101) | `consumeHistory` |

## Automation / Producer context

| Term | Meaning | Code |
| --- | --- | --- |
| Record | Published JSONL event record (schema v1). | `automation.Record` |
| Send result | Published per-message outcome. | `automation.SendResult` |
| Producer input | Published input line for `twi produce`. | `automation.ProducerInput` (T-177) |
| Outcome | Domain classification of a send: Sent, Unconfirmed, Invalid, AuthFailed, Unavailable, Rejected, LocalFailure. | `producer.Outcome` (T-110) |
| Exit code | CLI-only mapping of outcomes and errors ([ADR 0007](adr/0007-automation-command-output-contract.md), PLAN §7). | `cli.exitCode`, an alias of `parse.Code` (`cli/parse/codes.go`) (T-087) |
| Send receipt | What Twitch returned for a send. | `twitch.SendReceipt` (T-112) |
| Permit | Cross-process rate-limit reservation. | `sendquota` permit journal (`send_permits.go`) |
| Lease | Cross-process record of joined channels per account. | `sendquota.ChannelLease` |

## Identity & Access context

| Term | Meaning | Code |
| --- | --- | --- |
| Secret | A credential string that redacts itself in fmt and JSON output. | `secret.Secret` (T-079; was `auth.Secret`) |
| Credential | Login, user ID, client app, access and refresh tokens, scopes, expiry. | `auth.Credential` (T-104) |
| Client app | Twitch application identity (ID plus optional secret). | `auth.ClientApp` (T-104) |
| Rotation | Replacement of access and refresh tokens after a refresh. | `auth.RefreshResult` (T-050) |
| Account | A named credential slot ([ADR 0010](adr/0010-explicit-accounts-and-shared-live-runtime.md)). `default` when unnamed. | `credentials.Store` per account, `auth.ValidateAccountName`; `storage` files |
| Resolution | Which source supplied the effective credential (env > config > store) and whether the store was shadowed. | `credentials.Resolution` (T-107) |
| Profile | **A theme preset**, not an account (PLAN A25). The CLI command `twi profile` and its `runProfile*` functions keep the name. | `cli/profile_cmd.go`, `theme.Presets` |

## Presentation context

| Term | Meaning | Code |
| --- | --- | --- |
| Shell | The root Bubble Tea model and its routing. | `app.shellModel` |
| Pane | A framed rectangular region. | `pane.go` |
| Chrome | The fixed shell around the content: tab bar, status bar, pane titles, sidebar rows, composer card, help bar and theme page ([design system](design-system.md)). | `app/chrome` |
| Message card | One author's run of chat rows: a bar in the author's color over a fill tinted toward it. | `widget.MessageCardRow` |
| Overlay | A modal panel; at most one is open. | `overlayKind`, `overlayPanel` (T-137) |
| Timeline | Per-channel ordered messages plus reveal state, without UI types. | `app/timeline` (T-139) |
| Reveal | Animated appearance of a new message. | `reveal.Queue` (T-123) |
| Row / row block | Rendered terminal lines for one message. | `render.Row`, `chatRowBlock` |
| Composer / draft | Message input and its text. | `composerDraft` (T-138), `widget.LineEditor` (T-028) |
| Notice | A transient status-line message. | `widget.StatusNotice` (T-145) |
| Motion mode | `off`, `reduced`, `fast`. | `display.MotionMode` (T-078) |
| Layout mode / badge mode | Row layout and badge rendering choices. | `display.LayoutMode`, `display.BadgeMode` (T-078) |
| Tokens | Design colors derived from a palette. | `theme.Tokens` |

## Broadcast metadata context

| Term | Meaning | Code |
| --- | --- | --- |
| Broadcaster | The channel owner account, by ID. | `broadcast.Session.SelfID` (T-120) |
| Channel info | Title, category, tags. | `broadcast.ChannelInfo` (T-120) |
| Marker | Stream marker. The UI feature label stays "Stream markers". | `broadcast.StreamMarker` (T-120); UI file `stream_markers.go` (was `misc.go`) |
| Clip | A created clip reference. | `broadcast.Clip` (T-120) |
