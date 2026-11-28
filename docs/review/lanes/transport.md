# Lane: transport

Scope: `internal/twitch` (root domain types and ports), `internal/twitch/irc`, `internal/twitch/helix`, `internal/twitch/eventsub`, `internal/twitch/jsonbody`, `internal/sendquota`, `internal/assets`.
Verified by an adversarial pass at HEAD `b7702a9`. Every cited line was reopened. Line numbers in the original reviewer output for `eventsub/control.go`, `eventsub/moderation_data.go`, `eventsub/message_data.go`, `irc/rate_limit.go`, `sendquota/connection.go`, `sendquota/lock_unix.go`, `twitch/errors.go`, `twitch/messages.go` and `twitch/channel_name.go` were offsets into concatenated `cat` output. They are corrected below.

## Summary

Gates run for this lane: `go vet` and `go tool staticcheck` on `./internal/twitch/... ./internal/sendquota/... ./internal/assets/...` are both clean. Tests were not re-run in this pass.

Non-test sizes: `irc/client.go` 984, `irc/normalize.go` 573, `irc/managed_session.go` 434, `irc/producer.go` 342, `irc/rate_limit.go` 92, `eventsub/client.go` 403, `helix/transport.go` 366, `sendquota/leases.go` 301, `sendquota/quota.go` 278, `sendquota/connection.go` 134. The `internal/twitch` root has 17 non-test files and 1605 lines. Largest test file: `irc/irc_client_test.go` at 1258 lines.

What works: the port/adapter split is real.
- `internal/twitch` holds the domain types and ports. `internal/twitch/boundary_test.go` enforces that it imports no transport.
- helix shares one `transport` plus a typed `HTTPError`.
- IRC owns socket lifetime through `managedSession`.
- EventSub exists.
- `sendquota` coordinates rate limits across processes with flock and private journals.
- render has a single draw-time sanitizing funnel, `render/fragment.go:216` `fragmentFallbackText`, so chat rows are protected even when an adapter forgets to sanitize.

Main problems, by theme:
1. **God type and god files (main accent).** `irc.Client` has 23 fields and about eight responsibilities (NET-005). `Connect` is 148 lines and contains a 42-line `emit` closure. `normalize.go` mixes five normalizer families (NET-006). `managedSession` and `chatSession` carry 12 mirrored callbacks left over from gempir (NET-007). `sendquota` holds four concerns and repeats the same file plumbing 3 to 4 times (NET-016).
2. **Uneven anti-corruption layer.** IRC sanitizes the display fields it produces. EventSub sanitizes none (NET-001). The renderer re-sanitizes at draw time, so this is a domain-contract and parity defect, not a proven terminal injection. IRC emote ranges are applied after `textsafe.Display` removes runes (NET-002). Asset kinds and badge refs differ between adapters (NET-023).
3. **Send contract.** IRC `Send` returns nil, and then the session can still kill itself on an invalid reply id or a full queue (NET-003). The in-process limiter commits a send before the cross-process permit is granted, so a retry is wrongly reported as `ErrDuplicateMessage` (NET-004). The producer port carries a raw HTTP status, and cli makes up a 401 for IRC (NET-021).
4. **Duplicated knowledge.**
   - The OAuth refresh exchange exists twice. The IRC copy is never reached in production, because both production configs set `RefreshOAuth` (NET-008).
   - The IRC wire setup exists twice (NET-014).
   - Reply-id validation exists three times (NET-014).
   - The 100-channel cap is written out in at least 8 places (NET-017).
   - The drop policy differs per adapter (NET-015).
   - Helix pagination is hand-written twice (NET-019).
   - Helix config knobs are silently ignored (NET-018).
5. **Error cause loss.** `helix.credentialSafeError` and several EventSub, producer and app-auth paths do `errors.New(string)`. `twitch/errors.go:32-35` documents that this pattern breaks `errors.Is` (NET-009). Helix waits on a rate limit past the caller's deadline and then returns a bare ctx error (NET-020).
6. **Fat domain union.** `twitch.Event` carries all ten payload structs by value (NET-011). The size measurement comes from the original reviewer and was not re-measured. Provenance fields are repeated across payloads. `RawEvent.TODO` exists and is read only by a debug log line (`app/debug.go:212`). It is not persisted.
7. **Concurrency.** `Client.Join` holds `c.mu` across lease file IO with fsync. The parser goroutine needs the same lock and runs `lease.Remove` inline (NET-012). Producer leaves a phantom room after a failed JOIN write and never notices channel-level NOTICE failures (NET-013). EventSub treats any one malformed notification as fatal for the whole session (NET-029, new).

Status of the initial review (PLAN.md section 10):
- A2: partial. Helix sends are acknowledged. IRC `Send` can still return nil for lines the session later rejects (NET-003). The producer port leaks an HTTP status (NET-021).
- A4: partial. Drop counters exist, but the policy differs per adapter (NET-015).
- A5: shared cross-process scheduler done. The in-process duplicate rule and its ordering bug remain (NET-004). Rejection detail is inaccurate (NET-027).
- A6: `runtimeauth.Manager` exists. The IRC-private refresh code is still present (NET-008).
- A13: `twitch.ParseChannel` is done and used by the producer. The IRC client still uses `normalizeChannel`. Leases re-implement `ChannelKey` (NET-017).
- A14: `HTTPError` done. Cause loss on transport errors remains (NET-009, NET-020).
- A15: open. `irc/doc.go` claims the adapter owns reconnecting, but reconnect lives in chatservice and app (NET-024).
- A18: render funnel done. Adapter parity is missing (NET-001).
- A20: no benchmarks exist for the Event channel, quota or lease paths (NET-011, NET-025).
- A23: EventSub reader done. Sanitization parity is missing (NET-001). Robustness against bad frames is missing (NET-029).

Suggested order (each step keeps `go test -race ./internal/twitch/... ./internal/sendquota/...` green):
1. Correctness first: NET-004, NET-003 (with `irc/wire.go` from NET-014), NET-002, NET-013, NET-001, NET-009, NET-020.
2. Mechanical splits: NET-014 `wire.go`, then NET-007 (collapse callbacks), then NET-005 (client.go split) and NET-006 (normalize split), then NET-008 (delete the refresh duplicate), then NET-012.
3. Consolidation: NET-015 (`eventstream` sink), NET-016 (`sendquota` privatefs/Store), NET-018 and NET-019 (helix), NET-010 (EventSub subscriptions via helix), NET-017.
4. Domain reshaping last: NET-021, NET-023, NET-011, NET-028, NET-022, NET-024 to NET-027, NET-029.

## Findings

### NET-005 — irc/client.go god file and god type: `Client` has 23 fields and about eight responsibilities
- **Severity:** high
- **Category:** god-type
- **Effort:** L
- **Locations:** `internal/twitch/irc/client.go:104-139` (struct), `:220-367` (Connect, 148 lines), `:259-300` (emit closure), `:306-353` (maintenance goroutines), `:369-446` (registerHandlers), `:448-538` (auth-refresh connect loop), `:717-751` (refresh persistence), `:753-777` (error helpers), `:779-817` (channel helpers), `:819-922` (OAuth HTTP refresh), `:924-972` (roles), `:973-984` (reserveSend)
- **Evidence:** 984 lines. `Client` fields: `channelLease, validateOAuth, validationInterval, reservePermit, roles, client, username, token, channels, buffer, now, refresh, logger, onOAuthRefresh, mu, done, closeOnce, connectStarted, limiter, droppedEvents, connected, registrations, lastEventAt` (23). The one `c.mu` guards roles, channels, token, the current session and the lease (`:424-427`, `:521-528`, `:630-648`, `:950-963`).
- **Problem:** The type has eight reasons to change:
  1. Session lifecycle.
  2. Event sink and drop policy.
  3. Connection-state tracking.
  4. Maintenance goroutines (lease errors, hourly validation).
  5. Auth-refresh orchestration.
  6. An OAuth HTTP exchange.
  7. Own-role tracking.
  8. Channel set, 100-cap and send permits.

  The emit closure and maintenance loops cannot be unit-tested without a full `Connect`. The shared mutex causes the contention described in NET-012.
- **Recommendation:** Split without changing behavior, one commit per step. Run `go test -race ./internal/twitch/irc/...` after each step.
  1. `irc/errors.go`: move `credentialSafeError`, `redactError`, `errMissingChannel` and `errAuthRetryable`. `irc/errors_test.go` already exists and can absorb the tests.
  2. `irc/channels.go`: move `normalizeChannels`, `normalizeChannel`, `containsChannel` and `stripControlChars`. Replace `containsChannel` with `slices.Contains`.
  3. `irc/roles.go`: `type roleTracker struct{ mu sync.RWMutex; roles map[string]sendquota.Role }` with `observe(channel string, role sendquota.Role, joined bool)`, `reset()`, `forget(channel string)` and `forChannel(channel string) sendquota.Role`. Extract a pure `func roleFromBadges(badges map[string]int) sendquota.Role` from `:932-949`. `Client` keeps a `roles roleTracker` field. Keep the session-identity check (`expected != nil && c.client != expected`, `:952`) in `Client`, before it calls `roles.observe`.
  4. `irc/event_sink.go`: move `:278-299` into `type dropOldestSink` (or reuse NET-015's `eventstream.Sink`). Move `:260-277` into `type connectionState struct{ connected atomic.Bool; registrations atomic.Uint64; lastEventAt atomic.Int64 }` with `observe(ev twitch.Event, now time.Time) (reset bool)`, so the caller resets roles.
  5. `irc/maintenance.go`: `func (c *Client) startMaintenance(ctx context.Context, lease *sendquota.ChannelLease, emit func(twitch.Event)) (stop func())`, wrapping `:309-353`.
  6. `irc/auth_refresh.go`: `connectWithAuthRefresh`, `connectOnceWithAuthRefresh`, `persistOAuthRefresh` and `refreshPersistenceWarning`.
  7. Delete the HTTP refresh code per NET-008.
  8. `irc/handlers.go`: `registerHandlers`. After NET-007 it becomes a single `handle` function.

  Target: `client.go` at 300 lines or fewer (Config, Client, NewClient, Connect, Send, Join, Depart, Close), and every other new file at 250 lines or fewer. Split `irc_client_test.go` (1258 lines) along the same seams into `event_sink_test.go`, `auth_refresh_test.go` and `channels_test.go`. `roles_test.go` already exists.
- **Target:** `internal/twitch/irc/{client,errors,channels,roles,event_sink,maintenance,auth_refresh,handlers}.go`
- **Depends on:** NET-007, NET-008 (both can land before or after; the step order above assumes after)
- **Skills:** code-review-and-quality, clean-code-guard, code-perfection, refactoring-guru
- **Initial-review ref:** PLAN.md §2 (irc/client.go change frequency), §9

### NET-001 — EventSub adapter never sanitizes display text; domain types carry different guarantees per transport
- **Severity:** medium (downgraded from high: the render funnel `render/fragment.go:216` re-sanitizes every drawn fragment, so terminal injection through chat rows is not demonstrated)
- **Category:** security
- **Effort:** S
- **Locations:** `internal/twitch/eventsub/normalize.go:70`, `:72`; `internal/twitch/eventsub/message_data.go:42` (fragment text), `:74` (badge info); `internal/twitch/eventsub/control.go:55`, `:61-74`; `internal/twitch/eventsub/moderation_data.go:50`, `:71-75`, `:95-116`; for comparison `internal/twitch/irc/normalize.go:270-312`, `:410-421`; `internal/render/fragment.go:207-222`; `internal/app/activity.go:99-104`
- **Evidence:** `grep textsafe internal/twitch/eventsub` returns nothing. EventSub copies these values verbatim: `data.ChatterName`, `data.Message.Text`, the reply `Login`/`Name`/`Body`, `data.System`, fragment `Text`, badge `Info`, `base.ModeratorName`, `details.UserName`, `details.Reason`, and the `moderator_message`/`term_N`/`cited_rule_N` parameters. IRC wraps the matching fields in `textsafe.Display` (27 call sites in `irc/normalize.go`). The original claim "renderer draws DisplayName/ParentText raw" is **wrong**. `replyFragments` builds a `render.Fragment`, and every visible fragment passes through `fragmentFallbackText` → `textsafe.Display`.
- **Problem:** `twitch.ChatMessage`, `UserNotice` and `ModerationEvent` mean different things depending on the producing adapter. These consumers do not go through the render funnel, and their safety depends on the transport (needs-check per surface):
  - app strings built from `DisplayName` (`app/activity.go:100` cheer text, roster and mention autocomplete in `app/roster.go:136-147`);
  - history rows, which store raw EventSub text and sanitized IRC text, so stored data is inconsistent;
  - widths computed before draw.

  The IRC side is not complete either. `Notice.Channel`, `UserNotice.Params` (`irc/normalize.go:124`, which holds `msg-param-displayName`-style values) and `RawTags` stay raw. Today they reach only debug logs and the JSON output, which escapes them.
- **Recommendation:**
  1. Pin it first: add `internal/twitch/eventsub/normalize_escape_test.go`, mirroring `irc/normalize_escape_test.go`. Feed frames containing `\x1b[2J` and U+202E in `chatter_user_name`, `message.text`, `fragments[].text`, `reply.parent_message_body`, `system_message`, `moderator_user_name`, the ban `reason`, `moderator_message` and `terms[]`. Assert `textsafe.NeedsSanitizing(v) == false` for every string field of the produced event. Use a reflect walk helper so new fields are covered automatically.
  2. Add `internal/twitch/eventsub/sanitize.go` with `sanitizeChatMessage(*twitch.ChatMessage)`, `sanitizeUserNotice(*twitch.UserNotice)`, `sanitizeModeration(*twitch.ModerationEvent)` and `sanitizeBadges([]twitch.Badge)`. Apply `textsafe.Display` to DisplayName, AuthorLogin, Text, SystemText, Reply.{ParentLogin, ParentAuthor, ParentText}, Fragments[].Text, Badges[].Info, Reason, TargetLogin, TargetName, ModeratorLogin, ModeratorName and every `Parameters` and `Params` value.
  3. Call them at the single exit points: the end of `normalize()` (`normalize.go:87`), the `channel.chat.notification` return (`control.go:76`) and `normalizeModeration` (`moderation_data.go:133`).
  4. Make parity a test. Add `internal/twitch/adaptertest/hostile.go`, a test-only helper package with `AssertDisplaySafe(t, ev twitch.Event)`, and call it from both the irc and eventsub escape tests.
  5. Keep the render funnel as defense in depth. Do not add sanitization in app; the adapter is the boundary.
- **Target:** `internal/twitch/eventsub/sanitize.go` (new), `internal/twitch/adaptertest/` (new, test helper)
- **Depends on:** none
- **Skills:** security-and-hardening, code-review-and-quality, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A18, A23; ADR 0004 (normalize before rendering; ADR 0004 does not state a sanitization rule, so do not cite it as one)

### NET-002 — IRC emote ranges are applied to text after `textsafe.Display` removed runes
- **Severity:** medium (downgraded from high: reachability depends on Twitch passing C0/C1 or bidi controls before an emote, which needs-check)
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/twitch/irc/normalize.go:283-311` (PRIVMSG), `:106-130` (USERNOTICE), `:423-457` (`normalizeMessageFragments`), `:270-282` (the misleading comment); `internal/textsafe/textsafe.go:56-70`
- **Evidence:** `text := textsafe.Display(message.Message)` and then `Fragments: normalizeMessageFragments(text, emotes)`, which slices `[]rune(text)` using `emote.Start/End` taken from Twitch's `emotes` tag. Those indices refer to the raw message. `textsafe.Display` drops unsafe runes instead of replacing them (`textsafe.go:53-55`). The bounds check `emote.End >= len(runes)` (`:435`) silently skips an emote that now overruns.
- **Problem:** Each stripped rune before an emote shifts every later range by one. The emote lands on the wrong slice of text, or the trailing emote disappears. The comment at `:275-276`, "keeps the split points aligned with what is rendered", is wrong.
- **Recommendation:**
  1. Pin it first: in `irc/normalize_escape_test.go` (or a new `normalize_fragments_test.go`), add `TestEmoteRangesSurviveStrippedControls`. Use a `gempir.PrivateMessage{Message: "‎Kappa hi", Emotes: []*gempir.Emote{{ID: "25", Name: "Kappa", Positions: []gempir.EmotePosition{{Start: 1, End: 5}}}}}`. Expect fragments `[emote "Kappa"][text " hi"]` and `Text == "Kappa hi"`. Add the same test for `NormalizeUserNoticeMessage`.
  2. Build fragments from the raw text: `normalizeMessageFragments(message.Message, emotes)` in both normalizers.
  3. Inside `normalizeMessageFragments` and `splitMentionFragments`, apply `textsafe.Display` to each fragment's `Text`, including the fallback emote text at `:444`. `coalesceMessageFragments` already drops empty text fragments without refs (`:509`).
  4. Keep `Text: textsafe.Display(message.Message)` for the whole-message field.
  5. Rewrite the comment: "Twitch emote indices are code-point offsets into the raw message; fragments are cut from raw text and each fragment is sanitized after cutting."
- **Target:** `internal/twitch/irc/normalize.go` (after NET-006: `normalize_fragments.go`)
- **Depends on:** none (do it before or after NET-006, as its own commit)
- **Skills:** code-review-and-quality, clean-code-guard
- **Initial-review ref:** new

### NET-003 — IRC `Send` returns nil for lines the session later rejects; an invalid reply id or a full queue kills the whole session
- **Severity:** medium (downgraded from high: reply ids come from Twitch-issued message ids, and sendquota caps sends at 100 per 30s, so both triggers are hard to reach; the contract defect is real)
- **Category:** correctness
- **Effort:** M
- **Locations:** `internal/twitch/irc/client.go:547-598`, `:82-101`, `:615-620`; `internal/twitch/irc/managed_session.go:261-268`, `:357-388`
- **Evidence:** `chatSession.Say/Reply/Join/Depart` return nothing. `managedSession.Reply` calls `s.fail(errors.New("invalid IRC reply message identity"))` for ids containing space, `;`, `\`, tab, CR, LF or C0 (`:377-386`). `Client.Send` only `TrimSpace`s the id (`:552`) and returns nil after `Reply` (`:596-597`). `enqueue`'s `default:` branch calls `s.fail("IRC outbound queue full; session closed")` (`:266`) for `Say`, `Reply` and `Depart` alike. All user-path enqueues pass `context.Background()` (`:370`, `:374`, `:387`), so the `<-ctx.Done()` arm never fires for them. `requireConnected` (`client.go:615`) is checked before enqueue, which is a TOCTOU window.
- **Problem:** Validation runs after `Send` has already reported success, and one bad line tears down every joined channel. This is fake success, and the failure amplifies.
- **Recommendation:**
  1. Pin it first: in `irc_client_test.go`, add `TestSendRejectsInvalidReplyIDWithoutClosingSession`. Use the existing fake session (via `newSession`) and record `Disconnect`/fail calls. `Send(ctx, OutboundMessage{Channel: "a", Text: "x", ReplyToMessageID: "a b"})` must return a non-nil error, and the session must stay up.
  2. Add `func validateReplyParentID(id string) error` to `irc/wire.go` (NET-014). Use the strictest union of the three current rules: valid UTF-8, at most 512 bytes, none of ` ;\` or tab/CR/LF, no `unicode.IsControl`. Call it in `Client.Send` before the limiter.
  3. Change `chatSession.Say` and `Reply` to return `error`. In `managedSession`, add `func (s *managedSession) offer(queue chan string, line string) error` that returns a new sentinel `errOutboundQueueFull` and does **not** call `s.fail`. Keep fail-fast `enqueue` for PONG/PING (`controls`) and `joins`. `Reply` returns the validation error instead of failing the session.
  4. `Client.Send` returns that error. Wrap it as `fmt.Errorf("%w: %w", twitch.ErrRateLimited, errOutboundQueueFull)`, or add `twitch.ErrSendQueueFull` if app needs to tell them apart (check `app/service_irc.go:76` callers).
  5. Document on `Client.Send`: "nil means queued on a registered session; Twitch acceptance is never confirmed on IRC."
- **Target:** `internal/twitch/irc/client.go`, `managed_session.go`, `wire.go`
- **Depends on:** NET-014 (for `wire.go`; can inline first)
- **Skills:** clean-code-guard, code-review-and-quality
- **Initial-review ref:** PLAN.md §10 A2

### NET-004 — In-process limiter records the send before the cross-process permit, so a retry gets `ErrDuplicateMessage`; the 20/100 rule has two owners
- **Severity:** medium
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/twitch/irc/client.go:577-597`, `:973-984`; `internal/twitch/irc/rate_limit.go:13-19`, `:46-48`, `:49-74`; `internal/sendquota/quota.go:127-130`, `:178-187`
- **Evidence:** `Send` calls `c.limiter.allowForRole(...)`, which appends to `l.sent` and sets `l.last[key] = now` (`rate_limit.go:71-72`). Only then does it call `c.reserveSend`, which maps `sendquota.ErrLimited` to `twitch.ErrRateLimited` (`client.go:980-982`). Nothing rolls back on failure. `chatSendLimit = 20` and `limit = 100` (`rate_limit.go:14`, `:61`) duplicate `quota.go:178-181`. `sendquota` also enforces the 1s per-channel pace (`quota.go:127-130`), which the in-process limiter does not know about.
- **Problem:** Suppose a user is paced by another twi process, or by the 1s rule. They retry the same text within 30s and are told "identical to your last message", although nothing was sent. The phantom entry also inflates the in-process 20/30s count.
- **Recommendation:**
  1. Pin it first: in `irc_client_test.go`, set `Config.ReservePermit` to return `sendquota.ErrLimited` once and nil afterwards. The first `Send("hi")` must return `ErrRateLimited`. The second `Send("hi")` must return nil, not `ErrDuplicateMessage`.
  2. Replace `sendLimiter` with `type duplicateGuard struct{ mu sync.Mutex; now func() time.Time; last map[string]time.Time }` with `check(key, text string) error` and `commit(key, text string)`. Delete `sent`, `limit`, `chatSendLimit`, `chatSendWindow` and the privileged branch. `sendquota` becomes the single owner of 20/100 per 30s.
  3. `Send` order: `guard.check` → `reserveSend` → `session.Say/Reply` (returns an error after NET-003) → `guard.commit` only on success.
  4. Delete the test-only `allow` (`rate_limit.go:46-48`). Port `rate_limit_test.go` and `roles_test.go` to `check`/`commit`.
  5. Rename the file to `irc/duplicate_guard.go`.
- **Target:** `internal/twitch/irc/duplicate_guard.go`
- **Depends on:** none (NET-003 makes step 3 complete)
- **Skills:** clean-code-guard, code-review-and-quality
- **Initial-review ref:** PLAN.md §10 A5

### NET-006 — irc/normalize.go mixes five normalizer families, a test-only dispatcher and hand-written clone helpers
- **Severity:** medium
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/twitch/irc/normalize.go:18-56`, `:58-268`, `:283-421`, `:423-527`, `:529-573`
- **Evidence:** 573 lines. Contents:
  - `normalizeMessage` (`:22-56`), whose own doc says it "exists for the wire-level tests" and which calls `time.Now()`. Its only caller is `irc_test.go`.
  - session, notice and raw normalizers;
  - PRIVMSG and USERNOTICE normalizers;
  - badge and tag parsing;
  - fragment, mention and emote splitting;
  - `cloneStringMap`, `cloneIntMap` and `cloneStringSlice` (`:544-573`), although `maps` and `slices` are already imported (`:6-7`);
  - `rawEventTODO` (`:18`), set on every `RawEvent`.
- **Problem:** The file grows along two axes, message type and fragment rules. A test-only path with a hidden clock ships in production code.
- **Recommendation:** Move code only; do not change behavior.
  1. `irc/normalize_session.go`: `NormalizeConnect`, `NormalizeDisconnect`, `NormalizeReconnectMessage`, `NormalizeNoticeMessage`, `NormalizeRawMessage`, `NormalizeRoomStateMessage`, `NormalizeUserStateMessage`, `NormalizeUserJoinMessage`, `NormalizeUserPartMessage`, `membershipEvent`. Move `authNoticeTexts` and `isAuthNoticeText` to `wire.go` (NET-014).
  2. `irc/normalize_chat.go`: `NormalizePrivateMessage`, `normalizeChatMessage`, `NormalizeUserNoticeMessage`, `normalizeReply`, `parseBitsTag`, `parseFirstMessageTag`.
  3. `irc/normalize_moderation.go`: `NormalizeClearChatMessage`, `NormalizeClearMessage`.
  4. `irc/normalize_badges.go`: `normalizeBadges`, `parseBadges`, `parseBadgeInfo`, `userLogin`.
  5. `irc/normalize_fragments.go`: `normalizeEmotes`, `normalizeMessageFragments`, `splitMentionFragments`, `isMentionRune`, `coalesceMessageFragments`, `twitchEmoteAssetRef`, `twitchEmoteStaticURLTemplate`.
  6. `irc/normalize_dispatch.go`: change `normalizeMessage(message gempir.Message, now time.Time) twitch.Event` so it is production code used by NET-007's single handler. Update `irc_test.go` to pass a fixed time.
  7. Replace the clone helpers with `func cloneNonEmpty[M ~map[K]V, K comparable, V any](m M) M { if len(m) == 0 { return nil }; return maps.Clone(m) }`, plus a slice twin. Preserve nil-for-empty; the existing tests pin it.
  8. Drop `rawEventTODO` when NET-011 step 1 lands.
- **Target:** `internal/twitch/irc/normalize_{session,chat,moderation,badges,fragments,dispatch}.go`
- **Depends on:** none
- **Skills:** code-review-and-quality, clean-code-guard, code-perfection
- **Initial-review ref:** new

### NET-007 — The 12-callback `chatSession` interface mirrors gempir's client although twi owns the session; collapse it to one dispatch handler
- **Severity:** medium
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/twitch/irc/client.go:82-101`, `:369-446`, `:493-499`; `internal/twitch/irc/managed_session.go:20-49`, `:132-199`, `:159`, `:390-434`
- **Evidence:** `chatSession` declares 12 `OnX(func(gempir.X))` setters. `managedSession` holds 12 callback fields, 12 setters (`:390-434`) and a type switch whose arms are all `if s.onX != nil { s.onX(*message) }` (`:152-198`). `registerHandlers` registers 12 closures, most of the form `emit(NormalizeX(message))`. `managedSession` calls the domain normalizer just to make a wire decision: `NormalizeNoticeMessage(*message).Notice.AuthFailed` (`:159`). The setters write without synchronization, so correctness relies on registration happening before `Connect`. `connectOnceWithAuthRefresh` type-asserts `ConnectContext` (`client.go:495`).
- **Problem:** This is a leftover speculative abstraction and the largest block of boilerplate in the package, about 120 lines. Adding a message type means editing four places (shotgun surgery).
- **Recommendation:**
  1. Pin it first: `managed_session_test.go` and `irc_client_test.go` must pass unchanged in behavior. Only the fake constructors change.
  2. In `managed_session.go`, replace the 12 fields and setters with immutable constructor arguments: `newManagedSession(username, token string, channels []string, onConnect func(), onMessage func(gempir.Message))`.
  3. In the read loop, keep handling PING/PONG, `001`, auth NOTICE (`isAuthNoticeText(message.Message)`) and RECONNECT, then call `s.onMessage(parsed)` for every message, including the NOTICE and RECONNECT ones that are forwarded today.
  4. Shrink `chatSession` to `ConnectContext(ctx) error; Disconnect() error; Join(...string); Depart(string); Say(...) error; Reply(...) error`. Delete `Connect()` and the type assertion.
  5. In `Client`, write `func (c *Client) handler(session chatSession, emit func(twitch.Event)) func(gempir.Message)`. It type-switches only for the side-effecting cases: `*gempir.UserStateMessage` (role observation), `*gempir.UserPartMessage` for own login (lease removal, moved off-loop per NET-012) and `*gempir.NoticeMessage` (auth suppression when refresh is available). Everything else goes through `emit(normalizeMessage(msg, c.now()))`.
  6. Change `var newSession` to the new signature and update the test fakes.
- **Target:** `internal/twitch/irc/managed_session.go`, `handlers.go`
- **Depends on:** NET-006 step 6
- **Skills:** clean-code-guard, code-review-and-quality, refactoring-guru
- **Initial-review ref:** new

### NET-008 — The OAuth refresh exchange is implemented twice; the IRC copy is never reached in production and classifies errors differently
- **Severity:** medium (downgraded from high: it is dead duplicate code, not a live bug)
- **Category:** duplication
- **Effort:** M
- **Locations:** `internal/twitch/irc/client.go:23-36`, `:40-80`, `:116`, `:204-212`, `:819-922`; `internal/twitch/irc/limits.go:7`; `internal/runtimeauth/manager.go:50`, `:129-180`; `internal/cli/cli.go:98-125`; `internal/cli/live_data.go:68-80`; `internal/cli/runtime_auth.go:46-80`; `internal/cli/credential_holder.go:46`; `internal/twitch/helix/app_auth.go:37`; `internal/twitch/helix/token_validator.go:16`; `internal/auth/oauth.go:22-27`
- **Evidence:**
  - Both production `irc.Config` constructions set `RefreshOAuth` (`cli.go:103`, `live_data.go:72`), so `oauthRefreshConfig.refresh` always returns at `:846-848`. The HTTP path is exercised only by tests (27 references in irc tests).
  - The IRC path returns a plain `"twitch OAuth refresh returned HTTP %d"` (`:886`). `runtimeauth.refreshLocked` joins `ErrAuthFailed` for 400, 401 and 403.
  - **Correction:** `c.refresh.available()` (`:837-843`) is the gate for both auth-notice suppression (`:398`) and refresh (`:500`), and it needs `RefreshToken`, `ClientID` and `ClientSecret`. Both production configs pass those fields for that reason (`cli.go:111-113`, `live_data.go:71`). `ClientSecret` and `RefreshToken` also feed logger redaction (`:187-191`) and `refreshPersistenceWarning` (`:735-750`).
  - Token URL literals: `irc/client.go:25`, `runtimeauth/manager.go:50`, `helix/app_auth.go:37`. Validate URL literals: `helix/app_auth.go:37`, `helix/token_validator.go:16`. Canonical constants exist in `auth/oauth.go:24`, `:27`.
  - `irc.OAuthRefresh`, a credential type, is defined in the adapter and used throughout cli.
- **Problem:** The same knowledge lives in two places with different error classification. About 100 lines of credential-carrying code are dead in production. cli has to import the IRC adapter just to pass refreshed credentials around.
- **Recommendation:**
  1. Pin it first: keep the irc tests that exercise refresh through `RefreshOAuth`. Delete or port the tests of the HTTP form exchange. `runtimeauth` already covers the HTTP exchange (check `runtimeauth/*_test.go`, and add a 400 → `ErrAuthFailed` case if missing).
  2. Move `OAuthRefresh` to the domain as `twitch.RefreshedCredentials` in `internal/twitch/token_validation.go` (or a new `credentials.go`, see NET-028). Keep the `Redactor()` method; `internal/twitch` already imports `internal/auth`. Do **not** put it in `runtimeauth`: `runtimeauth` imports `helix`, and an adapter must not depend on an application service. Keep `type OAuthRefresh = twitch.RefreshedCredentials` in irc for one commit, then delete it.
  3. Replace the availability gate with an explicit one. Either callers set `RefreshOAuth` only when `TokenCredentials.RefreshAvailable()`, and irc uses `c.refreshOAuth != nil`, or add `Config.RefreshAvailable bool`. Replace `RefreshToken` and `ClientSecret` with `Config.Secrets []auth.Secret`, used only for redaction. `persistOAuthRefresh` already receives the refreshed secrets.
  4. Delete from `irc.Config`: `ClientID`, `ClientSecret`, `TokenURL`, `HTTPClient`, `RefreshToken`. Delete from irc: `oauthRefreshConfig.refresh`, `oauthRefreshResponse`, `defaultOAuthTokenURL`, `oauthRefreshTimeout`, `eventOAuthRefreshFailed`, and `limits.go` (`maxOAuthRefreshBodySize`). After this, irc no longer imports `net/http`, `net/url` or `jsonbody`.
  5. Replace the URL literals with `auth.DefaultTwitchOAuthTokenURL` and `auth.DefaultTwitchOAuthValidateURL`. Check that helix and runtimeauth may import `internal/auth`; they already do.
  6. Update cli (`credential_holder.go`, `cli.go:1186-1210`, `runtime_auth.go`, `live_data.go`) to the new type. Verify with `go build ./... && go test ./internal/cli/... ./internal/twitch/irc/...`.
- **Target:** `internal/twitch` (type owner), `internal/runtimeauth` (sole HTTP refresh owner), `internal/twitch/irc` (consumer)
- **Depends on:** none
- **Skills:** clean-code-guard, code-review-and-quality, security-and-hardening
- **Initial-review ref:** PLAN.md §10 A6

### NET-009 — Error wrappers drop the cause chain (`errors.New(redacted string)`), the pattern `twitch/errors.go` says broke `errors.Is`
- **Severity:** medium
- **Category:** error-handling
- **Effort:** S
- **Locations:** `internal/twitch/helix/credentials.go:23-31`; `internal/twitch/errors.go:32-35`, `:52`; `internal/twitch/eventsub/client.go:139`, `:184`, `:191`, `:205`; `internal/twitch/helix/app_auth.go:46`, `:51`, `:77`, `:82`; `internal/twitch/irc/producer.go:221`, `:231`. Same pattern outside the lane: `internal/runtimeauth/manager.go` (the "OAuth refresh request failed" branch inside `refreshLocked`).
- **Evidence:** `credentialSafeError` returns `errors.New(action + ": " + redactCredentials(err.Error(), credentials))` (`:30`). `twitch/errors.go:32-35`: "The previous approach -- errors.New(redact(err.Error())) -- ... silently broke every errors.Is check downstream". `twitch.NewSafeError(detail, cause)` exists (`errors.go:52`). The other sites return fixed strings and discard the dial or HTTP error.
- **Problem:** Callers cannot tell TLS trust failures, DNS errors, timeouts and resets apart (no `errors.As(*net.OpError)` or x509 checks). Every helix adapter routes its transport errors through this function. Diagnostics lose the root cause.
- **Recommendation:**
  1. Pin it first: in a new `helix/credentials_test.go` (or the existing transport test), use an `http.RoundTripper` that returns `fmt.Errorf("dial %s: %w", token, errSentinel)`. Assert `errors.Is(err, errSentinel)` from `UsersClient.GetUsers`, and assert that the token string is absent from `err.Error()`.
  2. Change `:30` to `return twitch.NewSafeError(action+": "+redactCredentials(err.Error(), credentials), err)`. Keep the ctx passthrough. Check that `NewSafeError.Error()` returns only the safe detail and not the cause text; read `errors.go:45-58` before relying on it.
  3. For eventsub `:139`, `:191`, producer `:221`, `:231` and app_auth `:51`, `:82`, use `twitch.NewSafeError(fixedMessage, err)`. Redact first if the cause can echo a URL that carries a token. EventSub dial URLs carry no secret.
  4. Add a guard test in `helix` that fails if `credentials.go` contains `errors.New(action`. A source-grep test like `boundary_test.go` is acceptable.
- **Target:** `internal/twitch/helix/credentials.go`; `eventsub/client.go`; `irc/producer.go`; `helix/app_auth.go`
- **Depends on:** none
- **Skills:** clean-code-guard, code-review-and-quality
- **Initial-review ref:** PLAN.md §10 A14

### NET-010 — EventSub subscription creation bypasses the helix transport: duplicated auth headers, status mapping, no rate-limit typing, case-sensitive token prefix
- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/twitch/eventsub/client.go:164-211`, `:33`, `:62-67`; `internal/twitch/helix/credentials.go:82-87`; `internal/twitch/helix/transport.go:82-89`; `internal/twitch/messages.go:22`
- **Evidence:**
  - `subscribe` builds its own POST: `Authorization: "Bearer "+strings.TrimPrefix(c.config.Token(), "oauth:")` (`:187`, case-sensitive), its own `Client-Id`, its own 401/403 → `ErrAuthFailed`, and its own `jsonbody.Decode(…, 1<<20, …)`.
  - It discards the `json.Marshal` error: `body, _ :=` (`:181`).
  - helix strips the prefix case-insensitively (`accessTokenForValidation`, `credentials.go:82-87`).
  - A 429 comes back as plain `"EventSub subscription returned HTTP 429"`, with none of `HTTPError`'s `RetryAfter`/`RateLimitReset`.
- **Problem:** eventsub owns two jobs: the WebSocket protocol and a Helix REST endpoint. The REST half re-implements helix and drifts from it.
- **Recommendation:**
  1. Add `func BareAccessToken(token string) string` to `internal/twitch/messages.go` next to `NormalizeIRCOAuthToken`. Move the `accessTokenForValidation` body there and make `helix.accessTokenForValidation` call it, or replace its 3 call sites.
  2. Add `internal/twitch/helix/eventsub_subscriptions.go` with `type EventSubSubscriptionsClient struct{ transport; endpoint string }`, `NewEventSubSubscriptionsClient(ClientConfig)` and `Create(ctx, EventSubSubscription) (EventSubCost, error)` via `sendJSON`. Use `errorLabels` with `channelAPIReasons` or join `ErrAuthFailed` for 401/403 to keep today's semantics. Accept 202 only.
  3. In eventsub, declare the consumer-side port `type SubscriptionCreator interface{ Create(ctx context.Context, sub Subscription) (Cost, error) }`, with eventsub-owned `Subscription` and `Cost` types, so eventsub does not import helix. Add `Config.Subscriber SubscriptionCreator`. Wire it in cli where the eventsub config is built (`grep -n "eventsub.Config{" internal/cli`) with a small adapter over the helix client.
  4. Remove `APIURL` from `eventsub.Config`. Keep `HTTPClient` for `websocket.Dial` only.
  5. Keep the `TotalCost > MaxCost` check in eventsub, applied to the returned cost.
  6. Pin it first: the existing `eventsub/client_test.go` httptest server keeps passing after the subscription POST is routed through the injected creator. Add a 429 test asserting `errors.As(err, *helix.HTTPError)` in the adapter test.
- **Target:** `internal/twitch/helix/eventsub_subscriptions.go`; `internal/twitch/eventsub/subscribe.go`
- **Depends on:** NET-009
- **Skills:** code-review-and-quality, clean-code-guard
- **Initial-review ref:** PLAN.md §9, §13

### NET-011 — `twitch.Event` is a fat union copied by value; EventSub provenance fields are repeated across payloads; `RawEvent.TODO` is a debug-only artifact
- **Severity:** medium
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/twitch/client.go:41-53` (Event), `:94-117` (UserNotice), `:127-151` (ModerationEvent), `:213-220` (RawEvent); `internal/twitch/messages.go:50-90` (ChatMessage); `internal/twitch/irc/normalize.go:18`, `:53`, `:265`; `internal/app/debug.go:212`
- **Evidence:**
  - `Event` holds all ten payload structs by value. The original reviewer measured `Event` at 1600 B with an overlay probe; this was not re-measured here (needs-check).
  - `ChatMessage` and `UserNotice` each carry `DeliveryID`, `SourceChannelID`, `SourceChannelLogin`, `SourceMessageID` and `SourceBadges`.
  - **Correction:** `ModerationEvent` carries only `DeliveryID`, `SourceChannelID` and `SourceChannelLogin`. It has both `ModeratorName`/`ModeratorLogin` and `TargetName`/`TargetLogin`.
  - **Correction:** `RawEvent.TODO` is read in exactly one place, `app/debug.go:212` (`todo_present` log field). It is not persisted.
- **Problem:** The domain model is shaped by whichever transport arrived last, not by the ubiquitous language. A TODO marker is a domain field. Copy cost on the hot chat path is plausible but unmeasured (PLAN A20).
- **Recommendation:** Work in phases; each one compiles on its own.
  1. Delete `RawEvent.TODO`, `irc.rawEventTODO` and the debug field at `app/debug.go:212`. Remove `TODO:` from `normalize.go:53` and `:265`.
  2. Add `type Provenance struct{ DeliveryID, SourceChannelID, SourceChannelLogin, SourceMessageID string; SourceBadges []Badge }` in `internal/twitch/messages.go`. Embed it in `ChatMessage` and `UserNotice`. Promoted fields keep readers compiling. Fix the composite literals in eventsub (`normalize.go:70`, `control.go:55`) and in `app/history_chat.go:184`. For `ModerationEvent`, embed it as well; unused fields are acceptable, or keep it as is and document why.
  3. Document on `ModerationEvent` that `*Login` is the key and `*Name` is the display name, matching `ChatMessage.AuthorLogin` and `DisplayName`. Consider renaming to `ModeratorDisplayName` and `TargetDisplayName` in a later rename-only commit.
  4. Add `BenchmarkEventChannelThroughput` in `internal/twitch` (a `_test.go` with `b.ReportAllocs`, sending `Event{Kind: EventMessage, Message: …}` through a buffered channel of 128) before considering step 5.
  5. Only if step 4 shows a material cost: switch the payloads to pointers or a sealed `Payload` interface. This touches app, chatservice, history and output, so coordinate with those lanes.
- **Target:** `internal/twitch/client.go`, `messages.go`
- **Depends on:** NET-006 (step 1 touches normalize.go)
- **Skills:** code-review-and-quality, performance-engineering, clean-code-guard
- **Initial-review ref:** PLAN.md §2, §10 A20

### NET-012 — `Client.Join` holds `c.mu` across file-lock and fsync IO; the parser goroutine contends for `c.mu` and runs `lease.Remove` inline
- **Severity:** medium
- **Category:** concurrency
- **Effort:** M
- **Locations:** `internal/twitch/irc/client.go:625-652`, `:422-439`, `:265-276`, `:950-963`; `internal/sendquota/leases.go:97-106`, `:171-229`, `:262-299`; `internal/sendquota/lock_unix.go:13-42`
- **Evidence:**
  - `Join` does `c.mu.Lock()` … `c.channelLease.Add(ctx, normalized)` … `c.mu.Unlock()`.
  - `Add` takes `l.mu`, then `lock()`, which polls flock every 20 ms until ctx is done (`lock_unix.go:24-41`), then reads and atomically rewrites the journal with `file.Sync()` and `dir.Sync()`.
  - The parser goroutine takes `c.mu.Lock()` in `observeOwnRoleFrom` (`:950`) and, via `emit`, in `resetRoles` (`:963`).
  - Own-PART calls `lease.Remove` with a 3s bound inside the read loop (`:428-431`).
- **Problem:** Disk latency, or another process holding the account lease lock, stalls chat delivery and PING handling. The read deadline is 90s, so the session usually survives, but every message waits. Holding a mutex across IO of unbounded latency also delays `Send` (`roleForChannel` takes RLock).
- **Recommendation:**
  1. Pin it first: add a test whose lease `Add` blocks on a channel. That needs a seam: give `Client` a `leaseStore interface{ Add(ctx, []string) error; Remove(ctx, string) error; Errors() <-chan error; Close() error }` that `*sendquota.ChannelLease` satisfies. Deliver USERSTATE through the session fake while `Add` blocks and assert it completes. Run with `-race`.
  2. In `Join`, compute `pending` under `c.mu` and release the lock. Call `lease.Add(ctx, normalized)` unlocked. Re-lock and set `c.channels = union(c.channels, normalized)` instead of overwriting with the snapshot, so concurrent Join/Depart are merged rather than lost. Re-check the 100 cap.
  3. Give `roleTracker` (NET-005 step 3) its own mutex.
  4. Move own-PART `lease.Remove` off the parser goroutine. Push the channel onto a buffered `leaseOps chan string` drained by the maintenance goroutine (NET-005 step 5), which emits errors.
- **Target:** `internal/twitch/irc/client.go`, `roles.go`, `maintenance.go`
- **Depends on:** NET-005
- **Skills:** code-review-and-quality, performance-engineering
- **Initial-review ref:** new

### NET-013 — Producer leaves a phantom room when the JOIN write fails, and its readiness wait ignores channel NOTICE failures
- **Severity:** medium
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/twitch/irc/producer.go:102-198` (Send, 97 lines), `:146-174`, `:175-183`, `:241-275` (reader), `:200-224`; `internal/cli/producer_bootstrap.go:81-83`
- **Evidence:**
  - `session.rooms[channel] = ready; session.leases[channel] = lease` (`:167-170`) is committed before `p.write(ctx, session, "JOIN #"+…)` (`:171`), with no rollback on error.
  - A ctx-cancelled write fails through `context.AfterFunc(... SetWriteDeadline(time.Now()))` (`:212`) while the socket stays up, and a failed JOIN write does not close the session (only a PRIVMSG failure does, `:193-196`).
  - The next `Send` sees `exists == true` and blocks in `select { case <-ready … case <-ctx.Done() }`.
  - `ready` is closed only by ROOMSTATE (`:263-274`). The reader ignores `NOTICE msg_channel_suspended`, `msg_banned` and the like, so a JOIN Twitch refuses also waits until ctx expires.
  - `p.mu` is held across connect and the readiness wait (`:106-107`), so other sends are serialized behind it. The bound comes only from the caller (`producer_bootstrap.go:81`).
- **Problem:** One cancelled first send makes the channel unusable for the rest of the session, with no JOIN retry. A refused JOIN looks like a timeout.
- **Recommendation:**
  1. Pin it first: in `producer_test.go`, use a fake `net.Conn` whose first `Write("JOIN #alpha")` fails and whose later writes succeed, and have the reader emit ROOMSTATE after the second JOIN. The second `Send` must write JOIN again and succeed. Add a second test where the server answers JOIN with `@msg-id=msg_channel_suspended :tmi.twitch.tv NOTICE #alpha :...`. Expect a typed error immediately.
  2. Write JOIN first, then commit `rooms` and `leases`. On write error, close the lease and return. The ROOMSTATE handler already tolerates unknown rooms (`:266`).
  3. In the reader, on a tagged NOTICE for a pending room, store the error in a `roomErr map[string]error` and close `ready`. The waiter reads it.
  4. Add `const roomReadyTimeout = 10 * time.Second` and wrap the ready wait with `context.WithTimeout(ctx, roomReadyTimeout)`.
  5. Extract `func (p *Producer) ensureRoom(ctx context.Context, s *producerSession, channel twitch.Channel) error` so `Send` shrinks to about 40 lines.
  6. Delete the redundant reply-id check at `:137`; `validateProducerWire` (`:333`) already rejects the same set.
- **Target:** `internal/twitch/irc/producer.go`
- **Depends on:** NET-014 (shared reply validation)
- **Skills:** code-review-and-quality, clean-code-guard
- **Initial-review ref:** PLAN.md §6 producer contract

### NET-014 — IRC wire knowledge is duplicated between `managedSession` and `Producer` (dial, registration, auth-notice detection, reply-id validation)
- **Severity:** medium
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/twitch/irc/managed_session.go:55-58`, `:108`, `:119-120`, `:251`, `:376-386`; `internal/twitch/irc/producer.go:55-59`, `:137`, `:206`, `:239-240`, `:256`, `:277`, `:317-341`; `internal/twitch/irc/normalize.go:82-104`
- **Evidence:**
  - Two `tls.Dialer` setups for `irc.chat.twitch.tv:6697`, each with a 15s timeout and TLS 1.2. Only the producer sets `ServerName`, which Go derives anyway.
  - Two CAP/PASS/NICK sequences. The session requests membership and the producer does not, which is intentional.
  - Auth-notice detection: `normalize.go:82-86` matches three bodies. `producer.go:256` lowercases the whole line and matches two substrings, so it misses `"login unsuccessful"`. **Correction:** this does not make the producer wait until ctx expires. Twitch closes the socket after an auth NOTICE, the reader ends, `session.done` closes, and `connect` returns `ErrAuthFailed` from `:289-290`. The impact is consistency, not a hang (needs-check against a real server).
  - Reply-id validation exists three times: `managed_session.go:377-386` (`r<0x20||0x7f`), `producer.go:137`, and `producer.go:333-340` (`unicode.IsControl` plus a 512-byte cap).
  - Two scanners with `Buffer(4096, 64*1024)` and two 15s write deadlines.
- **Problem:** Protocol fixes need two or three edits, and the copies have already drifted.
- **Recommendation:**
  1. Pin it first: add a `producer_test.go` case where the server replies `:tmi.twitch.tv NOTICE * :Login unsuccessful` and keeps the socket open. Expect `twitch.ErrAuthFailed` well before the test ctx deadline.
  2. Create `internal/twitch/irc/wire.go` containing:
     - `const twitchIRCAddr = "irc.chat.twitch.tv:6697"`;
     - `dialTimeout`, `writeTimeout` (15s each) and `maxLineBytes = 64 * 1024`;
     - `func dialTwitchIRC(ctx context.Context) (net.Conn, error)`;
     - `func registrationLines(caps []string, token, nick string) []string`;
     - `func validateReplyParentID(id string) error`, the strict union;
     - `func newLineScanner(r io.Reader) *bufio.Scanner`;
     - `authNoticeTexts` and `isAuthNoticeText`, moved from `normalize.go`.
  3. `producer.go:256`: parse the trailing NOTICE parameter and call `isAuthNoticeText`.
  4. Replace both dial closures, both registration loops and all three reply checks.
- **Target:** `internal/twitch/irc/wire.go`
- **Depends on:** none
- **Skills:** clean-code-guard, code-review-and-quality
- **Initial-review ref:** new

### NET-015 — The overflow policy differs per adapter (IRC drops oldest, EventSub drops newest) behind one `EventDropCounter` port
- **Severity:** medium
- **Category:** boundary
- **Effort:** S
- **Locations:** `internal/twitch/irc/client.go:254-300`; `internal/twitch/eventsub/client.go:264-275`; `internal/twitch/errors.go:59-66`
- **Evidence:** IRC evicts one queued event and retries (`:288-299`). EventSub's `select { case events <- event: case <-ctx.Done(): default: c.dropped.Add(1) }` drops the incoming event. `EventDropCounter`'s doc describes a single policy. EventSub additionally calls `setTerminal` for `EventError` before dropping, so error events survive overload.
- **Problem:** Consumers of gap accounting (PLAN A4) see different loss shapes depending on the transport. Drop-newest loses the latest moderation events in a live view. The emit logic is written twice.
- **Recommendation:**
  1. Decide on drop-oldest (it matches the IRC rationale) and record it in a short note in `docs/architecture.md` (transport section) and on the `EventDropCounter` doc.
  2. Create the adapter-side package `internal/twitch/eventstream` (not the domain) with `type Sink struct{ ch chan twitch.Event; dropped atomic.Uint64; done <-chan struct{} }`, `New(buffer int, done <-chan struct{}) *Sink`, `Emit(ctx context.Context, ev twitch.Event)`, `C() <-chan twitch.Event`, `Dropped() uint64` and `Close()`, moving `irc/client.go:278-299` there.
  3. Use it in irc (NET-005 step 4) and eventsub (replacing `:264-275` and the `dropped` field). Keep EventSub's `setTerminal` call in the eventsub wrapper.
  4. Pin it with a table test in `eventstream`: buffer 2, emit 3, assert events 2 and 3 remain and `Dropped() == 1`. Add a `-race` test with 3 concurrent emitters (IRC has 3: parser, lease watcher, validator).
- **Target:** `internal/twitch/eventstream/sink.go` (new)
- **Depends on:** none
- **Skills:** code-review-and-quality
- **Initial-review ref:** PLAN.md §10 A4

### NET-016 — sendquota is a god package of four concerns with copy-pasted private-file plumbing and hard-coded clocks
- **Severity:** medium
- **Category:** god-package
- **Effort:** M
- **Locations:** `internal/sendquota/quota.go:43-46`, `:52-62`, `:63-65`, `:73-85`, `:117-119`, `:131-148`, `:196-227`, `:232-262`; `internal/sendquota/connection.go:17-27`, `:32-44`, `:74-88`, `:101-133`; `internal/sendquota/leases.go:49-73`, `:181`, `:230-261`, `:262-299`; `internal/runtimeauth/manager.go` (`WithAccountLock` caller in `refreshLocked`)
- **Evidence:**
  - Four concerns: chat send permits (`quota.go`), IRC connection permits (`connection.go`), cross-process channel leases (`leases.go`), and a credential-refresh account lock (`WithAccountLock`, used by runtimeauth).
  - `XDG_STATE_HOME` resolution is copied 4 times (`quota.go:53-60`, `:233-240`, `connection.go:18-25`, `leases.go:50-57`).
  - The MkdirAll + Lstat + owned + perm + checkAncestors block is copied 4 times.
  - The CreateTemp/Write/Sync/Close/Rename/dir-Sync block is copied 3 times (`quota.go:196-227`, `connection.go:101-133`, `leases.go:262-299`). Only two copies check the short write.
  - The private-regular-file journal read is copied 3 times.
  - `time.Now()` is hard-coded in 3 places (`quota.go:96`, `connection.go:55`, `leases.go:181`).
  - Test-only wrappers: `Acquire` (no callers), `AcquireAt` and `reserveAt` (tests only).
- **Problem:** About 150 duplicated lines. A hardening change, such as opening journals with `O_NOFOLLOW` instead of Lstat-then-ReadFile, needs four edits and the copies already differ. The package name hides that credential refresh depends on it. Without an injectable root and clock, tests use `*At` variants and real time.
- **Recommendation:**
  1. Add `sendquota/privatefs.go` with:
     - `func stateDir(namespace string) (string, error)`;
     - `func ensurePrivateDir(dir string) error`;
     - `func readPrivateJSON(path string, maxSize int64, out any) (exists bool, err error)`, which opens with `O_NOFOLLOW` and fstat-checks to close the Lstat/ReadFile TOCTOU;
     - `func writePrivateJSONAtomic(path, tempPrefix string, maxSize int, v any) error`.

     Replace all copies. Pin with the existing `quota_test.go`, `roles_test.go`, `connection_test.go` and `leases_test.go`.
  2. Introduce `type Store struct{ root string; now func() time.Time }` with `func Default() (*Store, error)` and the methods `AcquireForRole`, `AcquireConnection`, `ReserveChannels` and `WithAccountLock`. Keep the package-level functions as one-line delegates for one release.
  3. Delete `Acquire`, `AcquireAt` and `reserveAt`. Tests construct `&Store{root: t.TempDir(), now: fake}`.
  4. Move `WithAccountLock` into a new `internal/accountlock` package that uses `privatefs`, either by exporting privatefs as `internal/privatefs` or by keeping a narrow copy. runtimeauth then imports `accountlock` instead of a "send quota" package.
  5. Rename the files: `send_permits.go`, `connection_permits.go`, `leases.go`, `privatefs.go`, `store.go`.
- **Target:** `internal/sendquota/{privatefs,store,send_permits,connection_permits,leases}.go`; `internal/accountlock` (new)
- **Depends on:** none
- **Skills:** clean-code-guard, code-review-and-quality, security-and-hardening
- **Initial-review ref:** PLAN.md §10 A5 (scheduler done; structure open)

### NET-018 — helix carries config knobs and labels that are silently ignored (`RequestTimeout`, `readAction`) and duplicate config/URL helpers
- **Severity:** medium
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/twitch/helix/transport.go:43-57`, `:127-146`, `:169-182`; `internal/twitch/helix/send_chat.go:43-52`; `internal/cli/producer_bootstrap.go:40`, `:163`; `internal/twitch/helix/chat_assets.go:19-34`, `:122-133`
- **Evidence:**
  - `RequestTimeout` is read only by `send_chat.go:47`. cli sets it for every adapter built from `hc` (`producer_bootstrap.go:40`, `:163`).
  - `errorLabels.readAction` is set at 15 call sites (users, markers, subscriptions, chat_assets, followers, streams, channels, followed_channels, clips, games, moderated_channels, send_chat, app_auth) and never read. `httpError` uses only `action` and `endpoint` (`http_error.go:135`).
  - `newTransport(..., policy ...*RetryPolicy)` takes a variadic optional pointer (`:43`).
  - `ChatAssetsClientConfig` re-declares `ClientConfig`'s fields. `helixChatAssetURL` duplicates `queryURL`.
  - `NewSendChatClient` defaults to `&http.Client{}` with no timeout (`send_chat.go:45`), which is masked by its own per-attempt timeout.
- **Problem:** Fake knobs: a timeout set by the operator does nothing for most adapters. Dead labels cost readers time.
- **Recommendation:**
  1. Give `RequestTimeout` one meaning: a per-attempt timeout in `transport`. Add a `timeout time.Duration` field. `getJSON` and `doJSON` wrap each attempt in `context.WithTimeout` when it is positive. Remove `SendChatClient.timeout` and its loop-local wrapper.
  2. Delete `errorLabels.readAction` and its 15 initializers (mechanical: `grep -rn "readAction" internal/twitch/helix`).
  3. Change the signature to `newTransport(cfg ClientConfig) transport` and update every constructor (`grep -n "newTransport(" internal/twitch/helix`).
  4. Replace `ChatAssetsClientConfig` with `struct{ ClientConfig; ChannelEmotesEndpoint, GlobalEmotesEndpoint, ChannelBadgesEndpoint, GlobalBadgesEndpoint string }`. Replace `helixChatAssetURL` with `queryURL`, making sure `queryURL` skips an empty `broadcaster_id`.
  5. Remove the `&http.Client{}` default in `NewSendChatClient`; `newTransport` already defaults.
  6. Pin it with the existing helix tests, plus a new test where a server stalls a GET and `RequestTimeout: 50ms` makes `GetUsers` fail fast.
- **Target:** `internal/twitch/helix/transport.go`, `send_chat.go`, `chat_assets.go`
- **Depends on:** none
- **Skills:** clean-code-guard, code-review-and-quality
- **Initial-review ref:** PLAN.md §2 (HTTP reuse)

### NET-020 — A Helix read that waits on a rate limit returns a bare context error, hiding the 429/5xx cause from 5s UI callers
- **Severity:** medium
- **Category:** error-handling
- **Effort:** S
- **Locations:** `internal/twitch/helix/transport.go:228-243`; `internal/twitch/helix/http_error.go:56-97`; `internal/twitch/helix/send_chat.go:61-71`; `internal/app/request_context.go:15`
- **Evidence:** `getJSON` has `delay := rateDelay(...)`, then `if delay > t.retry.MaxDelay { return decoded, failure }`, then `if err = t.retry.WaitFunc(ctx, delay); err != nil { return decoded, err }`. The default `MaxDelay` is 2 minutes (`http_error.go:57`). App callers use 5s budgets (`request_context.go:15` and others). A `Ratelimit-Reset` 30s out therefore sleeps until the deadline and returns `context.DeadlineExceeded`, discarding `HTTPError`. `SendChatClient` at least wraps the wait error (`send_chat.go:70`). The condition chain is duplicated (`transport.go:234-240`, `send_chat.go:62-68`).
- **Problem:** The user sees a generic timeout instead of "Twitch rate limited this request", and goroutines are held for waits that cannot succeed.
- **Recommendation:**
  1. Pin it first: an httptest server returns 429 with `Ratelimit-Reset` 30s in the future, and the caller ctx has a 1s deadline. Assert `errors.As(err, &*HTTPError)` with status 429, and that the call returns in under 200ms.
  2. Add `func (p RetryPolicy) next(ctx context.Context, failure *HTTPError, attempt int, retryable func(*HTTPError) bool) (time.Duration, bool)`. It returns false when it is not retryable, when attempts are exhausted, when the delay exceeds `MaxDelay`, or when `now+delay` is past `ctx.Deadline()`. Use it in `getJSON` and `SendChatClient.Send`.
  3. When the wait fails, return `errors.Join(failure, err)` so both the HTTP cause and the ctx error are reachable.
- **Target:** `internal/twitch/helix/transport.go`, `http_error.go`, `send_chat.go`
- **Depends on:** none
- **Skills:** clean-code-guard, performance-engineering
- **Initial-review ref:** PLAN.md §10 A14

### NET-021 — Helix and the producer port leak wire DTOs and HTTP status codes past the adapter boundary; app_auth.go holds two unrelated clients
- **Severity:** medium
- **Category:** ddd
- **Effort:** M
- **Locations:** `internal/twitch/helix/send_chat.go:26-34`, `:53`, `:107-114`; `internal/cli/producer_bootstrap.go:81-95`, `:192-198`; `internal/twitch/helix/app_auth.go:17-104`, `:106-155`
- **Evidence:**
  - `SendChatResult` and `DropReason` are exported with json tags and returned as-is, alongside a raw `int` status: `Send(ctx, SendChatRequest) (SendChatResult, int, error)`.
  - The producer service's `Send` port has the same shape, `(producer.Acknowledgement, int, error)`. For the IRC path, cli fabricates `status = 401` when `errors.Is(err, twitch.ErrAuthFailed)` (`producer_bootstrap.go:85-88`), which proves the HTTP status has leaked into the application port.
  - `AuthorizationGrant` is exported with json tags.
  - `app_auth.go` holds `AppTokenClient` (its own `http.Client`, no causes in errors) and `AuthorizationClient` (on `transport`): two endpoints, two concerns.
- **Problem:** The application layer branches on HTTP status codes and Twitch JSON field shapes, contrary to `twitch/doc.go`. Every non-HTTP transport has to make up a status.
- **Recommendation:**
  1. Pin it first: the producer service tests (`internal/producer/*_test.go`) and `helix/send_chat_test.go` must pass before signatures change. Add a test that the IRC producer path classifies an auth failure without any status int.
  2. Add `internal/twitch/send_receipt.go` with `type SendReceipt struct{ MessageID string; Sent bool; DropCode, DropMessage string }` and domain sentinels `ErrSendOutcomeUnknown` (replacing `SendError.Ambiguous` checks) and `ErrSendRejected`. Keep `HTTPError` reachable through `errors.As` for diagnostics.
  3. Change `SendChatClient.Send` to `(twitch.SendReceipt, error)`. Map status to error classification inside helix. Rename `SendChatResult`/`DropReason` to unexported `sendChatResultWire`/`dropReasonWire`.
  4. Change the producer port to `Send(ctx, Request) (Acknowledgement, error)`, deriving the exit code from error classification (`errors.Is(err, twitch.ErrAuthFailed)` → 3, and so on). Coordinate with the cli/producer lane, which owns that file.
  5. Split `app_auth.go` into `helix/app_token.go` (`AppTokenClient`) and `helix/authorization_grants.go` (`AuthorizationClient`, returning a domain `twitch.AuthorizationGrant` without json tags).
- **Target:** `internal/twitch/send_receipt.go`; `internal/twitch/helix/{send_chat,app_token,authorization_grants}.go`; `internal/producer` (port)
- **Depends on:** NET-009
- **Skills:** code-review-and-quality, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A2, §9

### NET-029 — EventSub treats any single malformed or over-bound notification as fatal for the whole session (new)
- **Severity:** medium (needs-check: confirm the intent is fail-closed on every schema deviation)
- **Category:** error-handling
- **Effort:** S
- **Locations:** `internal/twitch/eventsub/client.go:375-390`; `internal/twitch/eventsub/normalize.go:40-42`, `:45-53`, `:67-69`; `internal/twitch/eventsub/control.go:49-54`, `:85-90`; `internal/twitch/eventsub/moderation_data.go:44-49`, `:62-69`, `:96-116`
- **Evidence:** In `run`, `event, err := normalize(frame); if err != nil { emit(EventError); return }` (`:385-389`), and returning closes the session and the lease (`:287-289`). `normalize` errors when:
  - a decode fails;
  - a delete has no target or a chat message has no identity;
  - a `moderator_message`, `term` or `cited_rule` value exceeds 2048 bytes;
  - there are more than 64 terms or cited rules.

  `EventError` also sets `terminal` (`:266-268`).
- **Problem:** One notification with an unexpected field type (a Twitch schema change), or one oversized moderation payload, disconnects every channel. The IRC adapter, by contrast, never fails on content. This is a poison-pill shape.
- **Recommendation:**
  1. Pin it first: add a `client_test.go` case that sends one notification with `"chatter_user_name": 5` (wrong type) followed by a valid chat notification. Expect the second message to arrive and a non-terminal error-type event to be emitted.
  2. Split errors into protocol-fatal ones (missing session, revocation, an invalid reconnect URL) and per-notification ones. Add `var errMalformedNotification = errors.New("malformed EventSub notification")`, wrap all normalize errors with it, and in `run` emit `twitch.Event{Kind: twitch.EventNotice, Notice: twitch.Notice{ID: "eventsub_malformed", Text: …}}` (or a debug log plus a counter) and `continue`.
  3. For the moderation bounds, truncate to 2048 bytes and 64 items with a marker instead of failing.
  4. Keep the existing behavior for revocation and handover failure.
- **Target:** `internal/twitch/eventsub/client.go`, `moderation_data.go`
- **Depends on:** NET-026 (if `run` is split first, apply there)
- **Skills:** code-review-and-quality
- **Initial-review ref:** PLAN.md §10 A23

### NET-017 — The 100-channel cap and channel canonicalization are restated across packages instead of living in the domain
- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/twitch/irc/client.go:172-173`, `:637-639`; `internal/twitch/irc/managed_session.go:54` (`joins` capacity 100), `:339`; `internal/twitch/irc/producer.go:153-154`; `internal/sendquota/leases.go:203`, `:218`, `:253`; `internal/twitch/helix/moderated_channels.go:38`; outside the lane: `internal/cli/record.go:57`, `internal/cli/consume_options.go:140`; `internal/twitch/channel_name.go:32` (`ChannelKey`)
- **Evidence:** The same platform fact is written out at least 8 times. The error string `"normal Twitch accounts support at most 100 joined channels"` appears twice in `client.go`. `leases.go:203` re-implements `ChannelKey` as `strings.ToLower(strings.TrimPrefix(strings.TrimSpace(channel), "#"))`; IRC also strips control characters, so the canonical forms can differ.
- **Problem:** Changing the cap, or adding verified-bot limits, becomes a search through the codebase.
- **Recommendation:**
  1. Add to `internal/twitch/channel_name.go`: `const MaxJoinedChannels = 100` and `var ErrTooManyChannels = errors.New("normal Twitch accounts support at most 100 joined channels")`.
  2. Replace each literal. irc `NewClient`/`Join` return `ErrTooManyChannels`. `sendquota.ErrChannelLimit` stays, but sendquota uses the constant. sendquota may import `internal/twitch`: `internal/twitch` imports only `internal/auth`, so there is no cycle.
  3. Replace `leases.go:203` with `twitch.ChannelKey(channel)`.
  4. Pin it with the existing tests that assert the error text. Verify with `grep -rn "> 100\|>= 100" internal --include='*.go' | grep -v _test`.
- **Target:** `internal/twitch/channel_name.go`
- **Depends on:** none
- **Skills:** clean-code-guard
- **Initial-review ref:** PLAN.md §10 A13

### NET-019 — helix cursor pagination is hand-written twice with different guards; the API base URL is repeated in each endpoint constant
- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/twitch/helix/followed_channels.go:61-88`, `:91-119`; `internal/twitch/helix/moderated_channels.go:49-89`; `internal/twitch/helix/chat_assets.go:12-17`; `internal/twitch/helix/send_chat.go:51`; `internal/twitch/helix/moderated_channels.go:25`; `internal/twitch/helix/app_auth.go:118`
- **Evidence:** `GetFollowedChannels` loops `page < maxFollowedChannelPages` and stops on an empty cursor or empty data. It has no repeated-cursor guard and no incomplete signal: when the page cap is hit it returns a partial list as complete. **Correction:** entries are deduplicated by login (`seen`, `:71-74`), so a repeated cursor wastes requests but does not produce duplicates. `GetModeratedChannels` re-implements the loop with `seenCursors`, a 4096-byte cursor cap and `ErrModeratorProofIncomplete`. Neither uses `queryURL`.
- **Problem:** The repeated-cursor guard exists only in the moderated walk. New paged endpoints will copy one of the two loops.
- **Recommendation:**
  1. Add `helix/pagination.go` with `func paginate[T any](ctx context.Context, t transport, endpoint string, query url.Values, labels errorLabels, maxPages int, visit func(page T) (cursor string, stop bool)) error`. It carries the seen-cursor and 4096-cap guards and returns `ErrPaginationIncomplete` on a guard trip or page exhaustion.
  2. Rewrite both walks on top of it. Make `ErrModeratorProofIncomplete` wrap `ErrPaginationIncomplete`. Followed channels can keep returning the partial list, but should log or mark it incomplete; decide with the app lane.
  3. Add `helix/endpoints.go` with `const helixBaseURL = "https://api.twitch.tv/helix"` and derive the defaults from it.
  4. Pin it first: a `followed_channels_test` case where the server returns the same cursor forever. Assert at most 2 requests and no duplicate entries.
- **Target:** `internal/twitch/helix/pagination.go`, `endpoints.go`
- **Depends on:** NET-018 step 4 (`queryURL`)
- **Skills:** clean-code-guard
- **Initial-review ref:** new

### NET-022 — Test-only code ships in production packages
- **Severity:** low
- **Category:** test
- **Effort:** S
- **Locations:** `internal/twitch/irc/normalize.go:22-56`; `internal/twitch/irc/client.go:924-929`; `internal/twitch/irc/rate_limit.go:43-48`; `internal/sendquota/quota.go:43-46`, `:63-65`, `:117-119`; `internal/twitch/fake_token_validator.go:1-86`; `internal/twitch/eventsub/capabilities.go:7`
- **Evidence:**
  - `normalizeMessage`: called only from `irc_test.go`.
  - `observeOwnRole`: called only from `roles_test.go`.
  - `sendLimiter.allow`: called only from `rate_limit_test.go` and `roles_test.go`.
  - `sendquota.Acquire`: no callers at all.
  - `AcquireAt` and `reserveAt`: called only from `quota_test.go` and `roles_test.go`.
  - `FakeTokenValidator` (86 lines, production package) is used by `cli/cli_test.go`, `doctor/doctor_test.go` and `twitch/token_validation_test.go`. The last is `package twitch`, an internal test.
  - `eventsub.MaxModerationChannels = 37` has no reader.
- **Problem:** The API surface is inflated, and a fake is compiled into the binary.
- **Recommendation:**
  1. Move `FakeTokenValidator` to `internal/twitch/twitchtest/fake_token_validator.go` and update `cli_test` and `doctor_test`. **Caveat:** `twitch/token_validation_test.go` is `package twitch`, so importing `twitchtest`, which imports `twitch`, would be an import cycle. Either convert that file to `package twitch_test` or give it a private fake.
  2. Delete `sendquota.Acquire`. Fold `AcquireAt`/`reserveAt` into NET-016's `Store`, or move them to `export_test.go`.
  3. Delete `observeOwnRole` and `sendLimiter.allow` with NET-004 and NET-005.
  4. Make `normalizeMessage` production code (NET-006 step 6).
  5. Delete `MaxModerationChannels`, or enforce it in `NewClient` next to the existing 300-subscription count (`client.go:80-86`).
- **Target:** `internal/twitch/twitchtest` (new)
- **Depends on:** NET-004, NET-006, NET-016
- **Skills:** clean-code-guard
- **Initial-review ref:** new

### NET-023 — `AssetRef.Kind` is stringly typed; adapters disagree on vocabulary ("twitch_emote" vs "emote") and EventSub badge refs carry a version-only ID
- **Severity:** low
- **Category:** ddd
- **Effort:** S
- **Locations:** `internal/twitch/messages.go:142-146`; `internal/twitch/irc/normalize.go:459-466`; `internal/twitch/eventsub/message_data.go:39-70`, `:47`, `:74`; `internal/assets/kind.go:5-10`; `internal/render/message.go:601-616`; `internal/render/badges.go:143`, `:254-269`
- **Evidence:**
  - IRC sets `AssetRef{Kind: "twitch_emote"}`. `assets.KindTwitchEmote = "twitch_emote"`. render has its own `emoteAssetKind = "twitch_emote"` and defaults only when `Kind == ""`.
  - EventSub sets `"emote"` (`:47`), `"user"`, `"cheermote"` and `"gif"`, with no URL.
  - New: EventSub badges set `Ref{Kind: "badge", ID: badge.ID}` (`:74`), where `badge.ID` is the version (for example `"1"`). render's `badgeAssetRef` keeps a non-empty `Ref.ID`, so the derived identity `SetID/ID` (`badges.go:254-258`) is skipped, and `subscriber/1`, `bits/1` and `premium/1` all resolve to asset id `"1"`. IRC badges leave `Ref` empty and get `subscriber/1`.
  - No consumer currently resolves badge or emote images by `Ref.Kind`/`Ref.ID` (only `app/inspect.go:156`, `:204`, `:216` display them), so the impact is latent (needs-check once image resolution lands).
- **Problem:** The ubiquitous language is not encoded in types, typos compile, and the two transports produce different identities for the same asset.
- **Recommendation:**
  1. Pin it first: a render test feeds an EventSub-normalized message and an IRC-normalized message with the same emote and badge, and asserts identical `Fragment.Ref` values.
  2. Add `type AssetKind string` to `internal/twitch/messages.go` with constants `AssetKindTwitchEmote = "twitch_emote"`, `AssetKindBadge = "badge"`, `AssetKindAvatar`, `AssetKindEmoji`, `AssetKindUser`, `AssetKindCheermote` and `AssetKindGIF`. Change `AssetRef.Kind` to `AssetKind`; untyped constant assignments still compile.
  3. Make `assets/kind.go` aliases of the twitch constants, and set render's `emoteAssetKind` and `badgeAssetKind` from them.
  4. In EventSub, use `AssetKindTwitchEmote` and fill `URL` from the static-CDN template (move `twitchEmoteStaticURLTemplate` next to `StaticEmoteCDNURL` in the domain). For badges, either leave `Ref` empty, as IRC does, or set `ID: badge.SetID + "/" + badge.ID`.
- **Target:** `internal/twitch/messages.go`, `internal/twitch/eventsub/message_data.go`
- **Depends on:** none
- **Skills:** code-review-and-quality, clean-code-guard
- **Initial-review ref:** ADR 0004

### NET-024 — Package docs drift from the code (assets, irc reconnect ownership); `EmoteIndex` misses do not share concurrent fetches
- **Severity:** low
- **Category:** docs
- **Effort:** S
- **Locations:** `internal/assets/doc.go:1-8`; `internal/twitch/irc/doc.go:1-12`; `internal/twitch/irc/managed_session.go:162-166`; `internal/chatservice/service.go:198-205`; `internal/assets/emote_index.go:90-113`
- **Evidence:**
  - The assets doc claims avatar lookups, emoji provider metadata, public image downloading and cache write-through. The package contains only `kind.go` and `emote_index.go`.
  - `irc/doc.go` says the adapter owns "connecting and reconnecting". RECONNECT returns `errors.New("twitch requested IRC reconnect")` (`managed_session.go:166`) and ends the stream. Reconnect is implemented in `chatservice/service.go:199` (`reconnect := func() bool`), and the app lane reports a second owner in `app/live_chat.go`.
  - `EmoteIndex.cached` unlocks before `fetch(ctx)` (`:94-96`), so N concurrent misses for one key do N fetches.
- **Problem:** Readers and agents follow package docs to find who owns a behavior. Duplicate fetches waste Helix quota.
- **Recommendation:**
  1. Rewrite `assets/doc.go` to describe `EmoteIndex` and the kind constants only.
  2. Rewrite `irc/doc.go`: "One connection attempt per Connect. RECONNECT, socket loss and auth exhaustion end the stream with a Disconnect event; reconnection policy belongs to internal/chatservice."
  3. Raise the two-owner reconnect issue with the app and chatservice lanes (PLAN A15).
  4. In `EmoteIndex`, add `inflight map[string]chan struct{}` so concurrent misses for one key wait on the first fetch. Pin it with a test that uses a blocking fake lister and 2 goroutines, and assert one fetch.
- **Target:** `internal/assets/doc.go`, `internal/twitch/irc/doc.go`, `internal/assets/emote_index.go`
- **Depends on:** none
- **Skills:** code-review-and-quality
- **Initial-review ref:** PLAN.md §10 A15

### NET-025 — Producer holds one `ChannelLease` per channel: one heartbeat goroutine and journal rewrite with two fsyncs every 5s for each
- **Severity:** low
- **Category:** performance
- **Effort:** S
- **Locations:** `internal/twitch/irc/producer.go:71-75`, `:156-170`, `:87-101`; `internal/sendquota/leases.go:85-94`, `:143-170`, `:262-299`
- **Evidence:** The default `Lease` calls `sendquota.ReserveChannels(ctx, login, []string{channel})` once per new channel. Each lease starts `go lease.heartbeat(...)` with a 5s ticker. Each heartbeat rewrites the shared account journal with `file.Sync()` and `dir.Sync()` under the account flock. At the 100-channel cap, by code arithmetic, that is 100 goroutines, about 20 rewrites per second and about 40 fsyncs per second contending for the same flock, plus 100 lease records. IRC `Client` and EventSub use one lease grown with `Add`. This was not measured.
- **Problem:** An unnecessary resource multiplier in a long-running producer.
- **Recommendation:**
  1. Give each `producerSession` one `*sendquota.ChannelLease`, created on the first channel and grown with `lease.Add(ctx, []string{channel})`. Replace `ProducerConfig.Lease` with `ReserveChannels func(ctx context.Context, login string, channels []string) (*sendquota.ChannelLease, error)`.
  2. `closeSession` closes that single lease.
  3. Add `BenchmarkReserveRoleAt` and `BenchmarkLeaseHeartbeat` in sendquota using `t.TempDir()` as a baseline before further IO tuning.
- **Target:** `internal/twitch/irc/producer.go`
- **Depends on:** NET-013
- **Skills:** performance-engineering
- **Initial-review ref:** PLAN.md §10 A20

### NET-026 — eventsub `Client.run` is a 108-line loop mixing readers, handover, dedupe and normalization; startup subscription pacing may not fit the connect timeout at 42 channels
- **Severity:** low
- **Category:** smell
- **Effort:** M
- **Locations:** `internal/twitch/eventsub/client.go:286-394`, `:212-278`, `:164-169`, `:50-88`, `:330`, `:345`; `internal/sendquota/connection.go:91-96`; `internal/twitch/eventsub/capabilities.go:6-11`
- **Evidence:**
  - `run` owns reader startup, the session_reconnect handover goroutine, a `seen` map plus a reslicing `order = order[1:]` dedupe of 4096 ids, revocation, normalization and lease errors.
  - It calls `time.Now().UTC()` directly (`:330`, `:345`).
  - `NewClient` hard-codes 128, 30s, 300, 1<<20 and the WS and API URLs.
  - `Connect` subscribes sequentially, 7 kinds per channel (`capabilities.go:10`), up to 294 POSTs at 42 channels.
  - Each `channel.chat.message` subscription first takes a `joins` permit from a 20-per-10s bucket (`connection.go:91-96`), so 42 channels wait about 20s for permits inside the `startup` ctx, which is `ConnectTimeout` (default 30s, `:71-73`). Whether this exceeds the budget in practice needs-check.
- **Problem:** Dedupe and handover can only be tested through a full WebSocket fake, and startup may time out at the documented maximum.
- **Recommendation:**
  1. `eventsub/dedupe.go`: `type deliveryDeduper struct{ seen map[string]struct{}; ring [4096]string; next int }` with `firstSeen(id string) bool`. Unit-test eviction.
  2. `eventsub/session.go`: `welcome` plus `readFrames(ctx context.Context, socket *websocket.Conn, keepalive int, out chan<- readResult)`.
  3. `eventsub/handover.go`: `func validateReconnectURL(raw, base string) (*url.URL, error)` (`:355-360`) and the dial goroutine.
  4. Add `Config.Now func() time.Time`, defaulting to `time.Now`.
  5. After NET-010, subscribe with bounded concurrency (4 workers), or document that `ConnectTimeout` must scale (`ceil(channels/20)*10s + margin`). Pin it with a fake permit and 42 channels.
  6. Name the constants `maxSubscriptionCost = 300`, `defaultBuffer = 128`, `defaultConnectTimeout = 30 * time.Second` and `maxFrameBytes = 1 << 20`.
- **Target:** `internal/twitch/eventsub/{client,session,handover,dedupe}.go`
- **Depends on:** NET-010, NET-015
- **Skills:** code-review-and-quality, performance-engineering
- **Initial-review ref:** PLAN.md §13

### NET-027 — The `ErrRateLimited` text hard-codes "20 messages per 30 seconds" but also covers the 100/30s bucket and the 1s per-channel pace
- **Severity:** low
- **Category:** ux
- **Effort:** S
- **Locations:** `internal/twitch/errors.go:72-75`; `internal/twitch/irc/client.go:973-984`; `internal/sendquota/quota.go:127-130`, `:178-187`
- **Evidence:** `ErrRateLimited = errors.New("sending too fast; Twitch limits chat to 20 messages per 30 seconds")`. `reserveSend` maps every `sendquota.ErrLimited` to it. `ErrLimited` fires for the account window (20 or 100) and for the per-channel pace (1s for non-privileged, or the explicit `--interval`).
- **Problem:** A moderator who sends twice within 1s with `--interval`, or a normal user paced at 1s, is told about the wrong limit.
- **Recommendation:**
  1. Make `reserveRoleAt` report why it is waiting. Return `*LimitError{Reason LimitReason; RetryAfter time.Duration}` with `LimitReason` being `AccountWindow` or `ChannelPace`, and implement `Is(target) bool { return target == ErrLimited }`.
  2. Make `twitch.ErrRateLimited`'s text neutral ("sending too fast for Twitch's chat limits"). irc joins a reason-specific detail via `twitch.NewSafeError`.
  3. Pin it with a test that `errors.Is(err, twitch.ErrRateLimited)` still holds and that the message names the per-channel pace for the 1s case.
- **Target:** `internal/sendquota/quota.go`; `internal/twitch/errors.go`
- **Depends on:** NET-016
- **Skills:** clean-code-guard
- **Initial-review ref:** PLAN.md §10 A5

### NET-028 — The `internal/twitch` root mixes subdomains in misnamed flat files; restructure files before the package grows
- **Severity:** low
- **Category:** ddd
- **Effort:** S
- **Locations:** `internal/twitch/client.go:1-220`; `internal/twitch/messages.go:1-175`; `internal/twitch/token_validation.go:1-142`; `internal/twitch/channel.go:1-118`; `internal/twitch/chat_asset.go:1-75`; `internal/twitch/doc.go:1-32`
- **Evidence:** 17 non-test files, 1605 lines. `client.go` holds no client; it holds the ports (`ChatClient`, `ChannelJoiner`, `OutboundMessage`) plus `Event` and every payload. `messages.go` holds the chat model and also `NormalizeIRCOAuthToken` (`:22`, a credential rule) and `StaticEmoteCDNURL` (`:148`, a CDN URL parser). Identity and credentials are in `token_validation.go` and `fake_token_validator.go`. Audience lookups are spread over six small files.
- **Problem:** The ubiquitous language is scattered. "Where is the token prefix rule?" leads to `messages.go`.
- **Recommendation:** Restructure files only, staying in `package twitch` so there is no import churn.
  1. `client.go` → `chat_session.go` (ports, `OutboundMessage`) plus `chat_event.go` (`Event`, `EventKind`, payload structs).
  2. Split `messages.go` into:
     - `chat_message.go`: `ChatMessage`, `MessageFragment`, `Badge`, `Emote`, `Reply`, `AssetRef`, `MaxChatMessageRunes`, `IsLoginRune`;
     - `credentials.go`: `NormalizeIRCOAuthToken`, `BareAccessToken` from NET-010, `TokenCredentials`, `RefreshedCredentials` from NET-008;
     - `emote_cdn.go`: `StaticEmoteCDNURL` plus the template from NET-023.
  3. Leave the small audience files alone unless they are touched anyway. Merging 6 files of 10 to 31 lines into `audience.go` is optional.
  4. Update `doc.go` with a subdomain map.
  5. Promote a subdomain to a subpackage only when it passes about 600 lines, and extend `boundary_test.go` when it does.
- **Target:** `internal/twitch/{chat_session,chat_event,chat_message,credentials,emote_cdn}.go`
- **Depends on:** NET-008, NET-010, NET-023 (for the new symbols)
- **Skills:** code-review-and-quality
- **Initial-review ref:** PLAN.md §9

## Rejected

None rejected outright. Original-reviewer claims withdrawn or corrected while verifying:
- NET-001: "renderer draws DisplayName/ParentText raw" is false. `render/fragment.go:216` sanitizes every drawn fragment. Severity lowered to medium. "Breaks the ADR-0004 rule" is overstated: ADR 0004 states no sanitization rule. "IRC sanitizes every display field" is not quite true either (`Params`, `Notice.Channel` and `RawTags` stay raw, though they are not drawn).
- NET-003: lowered from high to medium. The triggers are hard to reach in practice; the contract defect remains.
- NET-005: `Client` has 23 fields, not 25.
- NET-008: deleting `ClientID`, `ClientSecret` and `RefreshToken` from `irc.Config` needs a replacement availability gate and redaction inputs, because `available()` depends on them. The original proposal to move the type to runtimeauth would make an adapter depend on an application service; the type goes to `internal/twitch` instead.
- NET-011: `RawEvent.TODO` is not persisted. It is read only by `app/debug.go:212`. `ModerationEvent` lacks `SourceMessageID` and `SourceBadges`.
- NET-014: the producer missing "login unsuccessful" does not cause a wait until ctx expires. The socket closes and `connect` returns `ErrAuthFailed`.
- NET-019: a repeated followed-channels cursor does not produce duplicate entries (they are deduplicated by login). It only wastes requests and hides incompleteness.
- NET-022: moving `FakeTokenValidator` to `twitchtest` creates an import cycle for `twitch/token_validation_test.go` (`package twitch`) unless that test is converted.
- Line numbers were corrected throughout for `eventsub/{control,moderation_data,message_data}.go`, `irc/rate_limit.go`, `sendquota/{connection,lock_unix}.go`, `twitch/{errors,messages,channel_name}.go`.
