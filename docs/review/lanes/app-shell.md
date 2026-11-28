# Lane: app-shell

Scope: `internal/app` shell model (shell.go and its satellite feature files), the live chat adapters that still live in `internal/app` (live_chat.go, service_chat.go, service_irc.go, history_chat.go, fake_chat.go, recording.go, chat.go), and their composition in `internal/cli/dependencies.go` and `internal/cli/cli.go`.

Verification pass: every finding below was re-opened against the code at HEAD `b7702a9` (branch main, clean tree). `go vet ./internal/app/` exits 0. Line numbers are as of that commit.

## Summary

- **Size today:** shell.go has 2912 lines (PLAN §2 baseline: 3272). Since the baseline, feature files have been split off (keyboard, mouse, layout, pane_size, sidebar, tabs, overlay, status_metrics, ...) and related fields grouped into sub-structs (display/panes/frames/activity/metrics/runtime/emotes).
- **shellModel is still a god type.** It has 51 direct fields (shell.go:74-158) and 300 methods across the package's 56 non-test files (79 of them in shell.go). No sub-model owns its own Update or View.
- **Routing goes through shell.go.** `Update` (shell.go:608-626) special-cases `recorderErrorMsg`, then tries 4 handler functions, each a type switch. `updateAsyncResults` alone has 14 arms for messages owned by other files (shell.go:792-843). Every new async feature has to edit shell.go.

**Confirmed major problems:**

1. **Dead production code.** `LiveChatClient` (most of live_chat.go, about 700 lines, plus debug.go:83-101) is used only by tests. Its test files are live_chat_test.go (1693 lines), live_recording_test.go, message_drop_test.go and moderation_test.go:176. Production builds `ServiceIRCClient` (cli/dependencies.go:53) and `ServiceChatSource` (cli/cli.go:1369).
2. **Adapters and ports live in the UI package.** The production adapters `ServiceChatSource`, `ServiceIRCClient` and `HistoryChatSource` sit in `internal/app` with the event mapping and credential-safe error helpers. So do the shared value types `ConnectionState` and `SendRequest`/`SendResult`. None of these adapters imports Bubble Tea. The CLI composes them by importing the TUI package.
3. **channelState is a 28-field god struct.** Its invariants are enforced by callers in 6 files: 24 writes from shell.go, 10 from composer_send.go, 5 from command_palette.go, 3 from mention_autocomplete.go, plus keyboard.go and mock_source.go.
4. **Overlay exclusivity is enforced by convention.** There are six independent `open` booleans, and the overlay list is repeated in 8 places: anyOverlayOpen, closeOtherOverlays, layout, viewContent, routeKeyToOpenPanel, handleOverlayMouse, handlePaste, and the updateTerminalEvent mouse guard. The 8 lists disagree on order.
5. **shellLayout has 35 fields** with eight (height, contentHeight, framed) clumps.
6. **Hot path.** clampScroll -> chatRowCount -> visibleChatRowBlocks rebuilds the whole backlog's row blocks after every message. That is about 28% of CPU and 55% of allocations per docs/tui-performance.md:55. A one-line early return removes most of the cost in the common live case (scrollOffset == 0).
7. **Coupled back-pressure.** In ServiceChatSource, moderation delivery blocks while the other streams drop. Because recorder `Submit` runs on the same goroutine, a slow UI can stall durable history capture, which contradicts PLAN A4.
8. **Join replay blocks the event loop.** `ServiceIRCClient.readerChanged` runs blocking joins (30s timeout, on a context that `Close` does not cancel) on chatservice's event goroutine, and discards their errors.
9. **Line editing is reimplemented 4 times.** All four backspace by rune, not grapheme. The composer's space key bypasses the 500-rune cap. The Misc and Stream Info buffers have no cap at all.
10. **Test-only code in production files.** `FakeChatClient` is exported production code used only by tests. `newLiveModelWithClock`, `newMockModel` and `chatRows` are test-only. There are nil fallbacks that exist only for tests, and a 3168-line shell_test.go.

**Smaller problems:** misattached doc comments; "mock" names on the live reveal machinery; recorder capabilities discovered through anonymous interface assertions; five copies of the same 5s Helix timeout; the resolve-broadcaster-then-call plumbing copied 7 times; misc.go is the Stream Markers feature under a junk-drawer name.

**Initial-review status:**

| PLAN item | Status |
| --- | --- |
| A10 | Partly done. Files were extracted, but there are no sub-models with their own update/view. |
| A1 | Done in substance through chatservice.Service/Session. The old client was never deleted, and the adapters sit in the wrong package. |
| A4 | UI drop counters exist, but the moderation policy is inconsistent and capture is coupled to the UI through the shared goroutine. |
| A15 | Generation guards survive only in dead code. chatservice owns backoff. |
| A20 | Measured, still open. |
| A7 | Open for mock mode: RunMockWithOptions never sets `model.lifetime`. |

**Rejected:** SHELL-024 (duplicate of SHELL-005) and SHELL-025 (refuted: the shell already logs send and reconnect outcomes, and the IRC transport logs send/join/depart).

**Suggested order:**

1. Nits: SHELL-016, SHELL-015, SHELL-017, SHELL-014 step 1.
2. Mechanical file split: SHELL-002 phase A.
3. Delete the dead client and its test-only plumbing: SHELL-003, SHELL-029.
4. Fix the adapter contracts and their concurrency: SHELL-005, SHELL-006, SHELL-007, SHELL-008, SHELL-028, SHELL-026.
5. Move the adapters out of `internal/app`: SHELL-004.
6. Channel timeline: SHELL-009, SHELL-010, SHELL-019.
7. Overlays and layout: SHELL-013, SHELL-011, SHELL-012.
8. Helix plumbing: SHELL-020, SHELL-031.
9. Router and sub-models: SHELL-021, SHELL-022, SHELL-001.
10. Mock source: SHELL-027.
11. Test split: SHELL-030, alongside step 2 and later.

## Findings

### SHELL-002 — shell.go is a 2912-line god file: full split map to cohesive same-package files

- Severity: high
- Category: god-file
- Effort: L
- Locations: internal/app/shell.go:1-2912
- Evidence: More than 120 top-level declarations (see `grep -n '^func \|^type ' internal/app/shell.go`), spanning:

  | Area | shell.go lines |
  | --- | --- |
  | Bootstrap: RunClient, RunClientWithOptions, splashDeadline, programOptions | 431-493 |
  | Model and sub-state types | 74-428 |
  | Routing: Update, updateChatStream, updateTimers, updateAsyncResults | 608-843 |
  | Status line | 869-1041 |
  | Chat viewport | 1043-1121, 1422-1682 |
  | Empty state | 1116-1178 |
  | Sidebar view | 1205-1248, 1341-1420 |
  | Activity view | 1250-1339 |
  | Message-group painting | 1812-2013 |
  | Focus, filters, scroll | 2015-2085 |
  | Stream receive commands | 2087-2190 |
  | Moderation and userstate | 2192-2272 |
  | Ingestion and reveal pipeline | 2274-2559 |
  | Render options | 2561-2653 |
  | Composer and reply | 2655-2824 |
  | Help | 2826-2888 |
  | Text helpers | 1748-1810, 2890-2912 |

  PLAN §2 recorded 18 touches to shell.go in 60 commits.
- Problem: Unrelated responsibilities share one file. Every feature churns it and causes merge conflicts, and readers cannot find who owns a behavior (the Large Class / Long File smell).
- Recommendation: Phase A is pure moves inside package `app`: no renames, no signature changes, one commit per 3-5 steps. After every step run `go build ./... && go test ./internal/app/`.
  1. **run.go:** ClientOptions (52), fdWriter (70), RunClient (431), RunClientWithOptions (437), programOptions (491), isInteractiveTerminal (1725). Put splashDeadline (484) and the `splashDuration` const in splash.go.
  2. **model.go:** shellModel (74), twitchServices (171), `var _ tea.Model` (296), newShellModel (504), newLiveModelWithClockAndOptions (548), Init (583), activeChannelState (1734), activeChannelName (1741). Move newLiveModelWithClock (544, test-only, 28 test call sites) to a `_test.go` helper (see SHELL-029).
  3. **Sub-state types next to their feature:** channelMetricsState (202) -> channel_metrics.go; runtimeMetricsState (216) -> status_metrics.go; activityState (233) -> activity.go; emoteIndexState (247) -> emote_lookup.go; displayState (255) -> display_toggles.go; paneState (288) -> pane_size.go; frameState (270) -> new animation_clock.go.
  4. **tabs.go:** shellTab, tab consts, shellTabs, tabForShortcutRune (300-332).
  5. **focus.go (new):** shellFocus + consts (334-340), cycleFocus (2015), focusName (2826).
  6. **composer_send.go:** composerSendState + consts (342-350), queuedComposerSend (352), composerSendCompletedMsg (418), reconnectCompletedMsg (424) (or command_palette.go next to completeReconnect).
  7. **reply.go (new):** composerReplyContext (362), selectReplyMessage (2721), startReplyMode (2755), replyableMessages (2765), replyContextFromMessage (2783), displayReplyAuthor (2800), compactReplyText (2810), replyContextLine (2814).
  8. **composer.go:** insertComposerText (2663), truncateRunesAtClusterBoundary (2695), deleteComposerRune (2712).
  9. **update.go (new):** Update (608), updateTimers (742), updateAsyncResults (792).
  10. **chat_stream.go (new):** chatClient*Msg types (393-416), updateChatStream (636), markStreamClosed (712), receiveCommand (2112), nextClientMessageCommand (2124), nextConnectionStateCommand (2135), nextClientMembershipCommand (2147), nextClientUserStateCommand (2163), nextClientModerationCommand (2179), applyModeration (2199), applyUserState (2238), droppedMessageCount (857). While moving, fix the stray comment at 845-854 (SHELL-016).
  11. **mock_source.go:** mockIncomingMessageMsg (385), nextIncomingCommand (2087), the `mockIncomingDelay` const.
  12. **ingest.go (new):** ingestMessage (2286), enqueueMessage (2298), appendStaticMessage (2425).
  13. **reveal.go (new):** mockAnimationTickMsg (391), the `mockRevealDelay` const, nextRevealID (2389), completeReveals (2404), revealQueueStates (2448), hasPendingReveals (2463), scheduleRevealTick (2509), refreshActiveRevealRows (2545).
  14. **animation_clock.go:** scheduleFrameTick (2476), advanceFrame (2488), animationConfigFor (2561).
  15. **system_notification.go:** maybeNotifyForSystemEvent (2336), shouldNotifyForSystemEvent (2365), messageTargetsActiveChannel (2378).
  16. **stream_status.go** (wherever streamStatusTickMsg is declared): debugStreamStatusResolveFailed (731).
  17. **status_line.go (new):** statusWidth* consts (869-881), statusLine (883), statusMetricRuns (981), liveBadgeRuns (1004), badgeTextRun (1020), connectionStatusColor (1030).
  18. **chat_view.go (new):** chatRowBlock (368), visibleChatRows (1047), chatWindowStart (1078), chatView (1086), activeChatterLabel (1188), styleChatRowWindow (1428), chatRowCount (1488), visibleChatRowBlocks (1515), chatRenderParams (1563), messageVisibleForState (1648), chatRowBlockCount (1655), chatRowBlockRowCount (1666), emptyFilterRow (1673), visibleRows (2893). Move chatRows (1500, test-only) to a `_test.go` file.
  19. **chat_grouping.go (new, pure functions):** assignChatAuthorGroups (1584), chatGroupIdentity (1610), chatGroupIdentityOf (1615), chatGroupIdentityEqual (1631), chatAuthorGroupKey (1635; delete per SHELL-015), continuesActiveGroup (2601).
  20. **chat_empty_state.go (new):** noChannelHeadline/emptyState* consts (46-49), noChannelRows (1123), emptyStateLine (1139), emptyStateHeadline (1149), emptyStateScanner (1165).
  21. **message_group_view.go (new):** messageRowString (1812), messageGroupTint (1850), messageRailTint (1855), messageGroupBackground (1860), messageRailColor (1876), messageAuthorColor (1893), railGlyph (1916), messageGroupAuthorLabel (1930), messageGroupSeparatorString (1948), messageGroupPlainRuleString (1962), messageGroupHeaderString (1981).
  22. **sidebar.go (view section) or sidebar_view.go:** sidebarCloseAffordance const (44), sidebarView (1205), channelStatusIndicator (1341), channelStatusColor (1358), sidebarChannelLine (1380).
  23. **activity_view.go (new):** activityLogView (1250), activityLogLine (1286), activityKindGlyph (1322).
  24. **help.go (new):** helpView (1684), helpLineRuns (1702), helpLines (2839).
  25. **message_filter.go:** messageFilterForShortcutRune (2033), toggleActiveMessageFilter (2042), resetActiveMessageFilters (2048).
  26. **scroll.go (new):** scrollBy (2058), clampScroll (2066), maxScrollOffset (2077).
  27. **render_options.go (new):** renderOptions (2574), messageRenderOptions (2589), authorMeta (2627).
  28. **commands.go (new):** withAsyncAssetCommands (2522), batchNonNil (2532).
  29. **text_cells.go (new, pure):** clampMin (1748), fitLine (1755), terminalRowString (1786), backgroundStyledLine (1805), fitBlock (2905).
  30. **Layout constants:** move sidebarMinWidth..activityLogWideSize (32-37) to pane_size.go, and defaultShellWidth/Height (28-29) to model.go.

  Phase B, after SHELL-004 and SHELL-009: move the pure files (chat_grouping.go, text_cells.go, and the pure helpers of message_group_view.go) into the subpackage `internal/app/chatview`, which imports only render, theme and twitch.

  Acceptance: shell.go is deleted or under 150 lines; no non-test file in internal/app exceeds 600 lines; `git diff --stat` for phase A shows only moves (use `git diff -M --color-moved=zebra` to review).
- Target: internal/app/{run,model,update,chat_stream,ingest,reveal,animation_clock,status_line,chat_view,chat_grouping,chat_empty_state,message_group_view,activity_view,help,scroll,render_options,commands,text_cells,focus,reply}.go
- Depends on: none
- Skills: refactoring-guru, code-perfection, architecture
- Initial-review ref: PLAN.md §2 (largest files), §10 A10

### SHELL-001 — shellModel is a god type: 51 direct fields, 300 methods, no sub-model owns its own Update/View

- Severity: high
- Category: god-type
- Effort: XL
- Locations: internal/app/shell.go:74-158, internal/app/shell.go:608-626, internal/app/shell_view.go:21-84
- Evidence: There are 51 field declarations between shell.go:74 and :158, in comment-banded groups:
  - Collaborators and config: services, effectiveConfig, debugLogger, terminalOutput, lifetime, theme, mentionLogin, animationMode, avatarMode, mouseEnabled, debugRecording, recorder, recorderError, sourceDetail.
  - Chat content: channels, rowCache, incoming, nextIncoming, nextReveal.
  - Terminal and focus: width, height, focus, terminalFocused, activeTab.
  - Grouped state: display, panes, frames, activity, metrics, runtime, emotes.
  - Overlays and tabs: palette, themeSettings, emotePicker, channelPicker, categoryPicker, mentionAutocomplete, streamInfo, misc, helpExpanded, inspectOpen, leaderPending, pendingClearChat.
  - In-flight work: reconnectInFlight, nextSend, streamStatusTickScheduled, streamStatusErrorStreak, lastSystemNotification, followedChannelList, followedChannelsRequested, selfBroadcasterID.

  `grep -h '^func (m \*\?shellModel)' internal/app/*.go | wc -l` gives 300 methods: 79 in shell.go, 16 in command_palette.go, 14 in stream_info.go, and 11 each in status_metrics.go, composer.go and category_picker.go. viewContent (shell_view.go:21-84) calls 14 distinct `*View` methods directly on the root model (splash, themeSettingsPage, chat, sidebar, activityLog, streamInfo, misc, commandPalette, inspect, emotePicker, channelPicker, categoryPicker, composer, help), plus tabBarLine and statusLine. Handlers use the convention `func (m *shellModel) updateX(msg) (shellModel, tea.Cmd, bool)` returning `*m`.
- Problem: Every feature reads and writes the root model, so one change touches unrelated state. Every Update copies 51 fields plus nested state, and the mixed value/pointer convention makes it unclear which copy survives. Application logic (ingestion, moderation, reveal, send queue, Helix calls) shares one type with view code. That breaks SRP and the "UI layer depends inward" rule in PLAN §9.
- Recommendation: Do this after SHELL-002, SHELL-011 and SHELL-021.
  1. Introduce a read-only `viewEnv` struct in internal/app/view_env.go: `{tokens theme.Tokens; palette theme.Palette; layout shellLayout; now time.Time; frameElapsed time.Duration; animationMode animation.Mode; focus shellFocus; overlayOpen bool}`. Build it once in viewContent and pass it to every pane view instead of `m`.
  2. Introduce `shellEnv` in the same file, holding the shared mutable collaborators components may touch: `channels *channelStateSet; services twitchServices; lifetime context.Context; logger debuglog.Logger; now func() time.Time`.
  3. Extract value-type components, each exposing `update(msg tea.Msg, env *shellEnv) (handled bool, cmd tea.Cmd)` and `view(env viewEnv) string`, in this order, one PR each:
     - (a) statusBar (SHELL-022)
     - (b) streamMarkersTab (SHELL-020)
     - (c) streamInfoTab (stream_info.go)
     - (d) overlayStack (SHELL-011), holding palette, emote, channel, category, theme and inspect
     - (e) composerModel: composer text, reply, mention autocomplete, send-queue intents
     - (f) chatPane: scroll, filters, row rendering, group view
  4. Before each extraction, pin current behavior with the existing view/golden tests (shell_test.go, visual_polish_test.go, pane_size_test.go, screenshot_test.go). Do not edit those tests during extraction. If one must change, behavior changed, and that change goes in its own commit.
  5. The root keeps only width/height, focus, activeTab, the components, services, lifetime, and the routing table (SHELL-021).

  Stop condition: the root struct has 15 or fewer fields, and shell*.go/model.go/update.go contain only bootstrap, routing and composition.
- Target: internal/app/{view_env.go,status_bar.go,stream_markers.go,overlay_stack.go,composer_model.go,chat_pane.go}
- Depends on: SHELL-002, SHELL-011, SHELL-021
- Skills: refactoring-guru, architecture, clean-code-guard, code-perfection
- Initial-review ref: PLAN.md §10 A10; §9 Dependency direction

### SHELL-003 — LiveChatClient (most of live_chat.go) is dead in production; split out shared helpers, then delete

- Severity: high
- Category: smell
- Effort: M
- Locations: internal/app/live_chat.go:20-1222, internal/app/debug.go:83-101, internal/cli/dependencies.go:27, internal/cli/dependencies.go:52-53, internal/cli/cli.go:1369, internal/app/message_drop_test.go:22, internal/app/moderation_test.go:176
- Evidence:
  - Outside its own file, `grep -rn 'NewLiveChatClient\|NewRestartableLiveChatClient\|LiveChatClient\b' --include='*.go' . | grep -v _test` finds only the four debug.go methods (83, 90, 94, 98).
  - Test references: live_chat_test.go (77 references, 1693 lines), live_recording_test.go, message_drop_test.go:22/53/74 (struct literals), and moderation_test.go:176 (`TestLiveChatClientExposesModerationsOffTheMessageStream`).
  - Production builds `app.NewServiceIRCClient(...)` (cli/dependencies.go:53) and `app.NewServiceChatSource(...)` (cli/cli.go:1369).
  - The CLI dependency hook is still named `newLiveChatClient` (cli/dependencies.go:27,52; cli.go:532; cli_test.go:1147-1309), but it returns a ServiceIRCClient.
  - Helpers in live_chat.go that production still uses:
    - stateFromConnectionEvent (951), used at service_chat.go:289
    - messageFromNotice (1005) and messageFromUserNotice (1021), used at service_chat.go:307,310
    - credentialSafeDetail (1125), used at service_chat.go:195,274
    - credentialSafeSendError/credentialSafeSendDetail (1110/1135) and isRateLimited (1106), used at service_irc.go:78
    - redactCredentialText (1153)
    - nonEmptyStrings (1157)
    - LiveChatTransportFactory (85), used at cli.go:89 and service_irc.go:25
    - the error vars at 92-99 (ErrReconnect*, ErrLiveChat*), used in service_chat.go, service_irc.go and command_palette.go
- Problem: About 700 lines of concurrency code (locks, generations, WaitGroup, bridge goroutine) and about 1800 test lines are kept alive only by their own tests. Maintainers have to understand two reconnect lifecycles, and only chatservice's actually runs. PLAN §2 asked to extract live_chat.go's lifecycle "rather than duplicate". The extraction happened (chatservice.Service/Session), but the original was never removed.
- Recommendation:
  1. Inventory live_chat_test.go, message_drop_test.go and the live_recording_test.go cases. For each behavior ServiceChatSource/ServiceIRCClient must also guarantee, port the test to service_chat_test.go (create it if missing) before deleting anything: close while reconnecting, no emit after close (no send-on-closed-channel panic), runtime join/part replay after reconnect, drop-counter accounting, credential redaction in send errors. Mark any behavior chatservice does not provide as "needs-check" in the PR description, and do not silently drop it.
  2. Move the production helpers into new files in the same package:
     - chat_event_mapping.go: stateFromConnectionEvent, messageFromNotice, messageFromUserNotice, userNoticeSystemEventID, userNoticeRawTags, noticeDisplayFragments. Replace cloneAppStringMap with `maps.Clone` plus the existing empty->nil check.
     - chat_errors.go: retryHint and authFailedDetail (only if still referenced after step 3), credentialRedactor, credentialSafeError, credentialSafeSendError, credentialSafeDetail, credentialSafeSendDetail, detailOrFallback, redactCredentialText, isRateLimited.
     - chat.go: LiveChatTransportFactory (rename to ChatTransportFactory, keeping a type alias for one commit), ErrReconnectUnavailable, ErrReconnectInProgress, ErrLiveChatClientClosed (rename ErrChatSourceClosed), ErrLiveChatDisconnected (rename ErrChatDisconnected).
     - text_cells.go (SHELL-002): nonEmptyStrings.
  3. Delete LiveChatClient, LiveChatClientOptions, liveChatSession, all four exported constructors plus newLiveChatClient, defaultLiveChatBuffer (after SHELL-026 introduces its own const), the auto-reconnect constants (22-31), stateFromNotice, isTerminalEvent, debug.go:83-101, and the tests that cover only the deleted type (including moderation_test.go:173-180 and the message_drop_test.go cases on `&LiveChatClient{}`).
  4. While moving noticeDisplayFragments, rename its local `copy` (live_chat.go:1213), which shadows the builtin.
  5. Rename the CLI hook `runner.newLiveChatClient` to `newChatSource` (dependencies.go:27,52; cli.go:532; cli_test.go).
  6. Gates: `go vet ./... && go test -race ./internal/app/ ./internal/cli/ && go tool staticcheck ./internal/app/...`.
- Target: internal/app/{chat_event_mapping.go,chat_errors.go,chat.go}; delete LiveChatClient
- Depends on: none
- Skills: refactoring-guru, clean-code-guard, rust-systems-contracts
- Initial-review ref: PLAN.md §2 session lifecycle row; §10 A1, A15

### SHELL-004 — Live chat adapters and shared chat value types live inside the UI package (wrong dependency direction)

- Severity: high
- Category: boundary
- Effort: L
- Locations: internal/app/service_chat.go:15-375, internal/app/service_irc.go:14-127, internal/app/history_chat.go:18-229, internal/app/chat.go:82-116, internal/app/recording.go:11-18, internal/app/doc.go:1-8, docs/code-style.md:20
- Evidence:
  - ServiceChatSource wraps chatservice.Service, owns goroutines and recorder coverage, and maps chatservice.Event to ConnectionState (service_chat.go:98-174, 234-339). ServiceIRCClient replays joins on IRC readers (service_irc.go:36-58). HistoryChatSource (history_chat.go:30, used at cli/cli.go:1326) adapts internal/history.
  - None of the three files imports charm.land/*, yet all sit in the package that owns the Tea model.
  - The value types ConnectionState, ConnectionStatus, SendRequest and SendResult (chat.go:82-116) are produced by the adapters and consumed by the UI, so moving the adapters is impossible without moving these types too (otherwise there is an import cycle).
  - doc.go:3-5 says app owns the "fake chat client, and live-client adapter", and docs/code-style.md:20 repeats it. PLAN §9 targets a headless `internal/chat` that does not import app. The existing `internal/chatservice/boundary_test.go` is a ready template for enforcing that.
- Problem: Infrastructure code (goroutines, recorder coverage, reconnect, history replay) lives in the presentation layer, and the shared vocabulary types (ConnectionState, SendResult) are owned by the UI. Headless code cannot reuse the source mapping without importing Bubble Tea. In DDD terms, the "Live Chat Session" bounded context and the "Terminal UI" context are merged.
- Recommendation: Go convention keeps consumer-owned interfaces with the consumer. So the ChatSource/ChatSender/ModerationSource/... interfaces stay in app. Only the value types and the adapters move.
  1. Create package `internal/chatsource` (name chosen to avoid confusion with the existing `internal/chatservice`; PLAN §9 says `internal/chat`, so record the final name in docs/architecture.md). Move into contracts.go: ConnectionState, ConnectionStatus and its consts, SendRequest, SendResult, ChatTransportFactory, and the Err* vars from SHELL-003.
  2. In app/chat.go, leave type aliases (`type ConnectionState = chatsource.ConnectionState`, consts re-declared as `const ConnectionConnected = chatsource.ConnectionConnected`, ...) so the move compiles in one commit. Migrate callers and delete the aliases in a follow-up commit.
  3. Move ServiceChatSource (service_source.go), ServiceIRCClient (irc_client.go), HistoryChatSource (history_source.go), chat_event_mapping.go and chat_errors.go into internal/chatsource. Allowed imports: chatservice, twitch, output, auth, history, automation. Never app, render, theme or charm.land.
  4. Keep ChatRecorder where its consumers are. It is consumed by both the adapter and the shell (recording.go:22). Move the interface (extended per SHELL-005) to chatsource/contracts.go, and alias it from app.
  5. Update internal/cli/dependencies.go:53, cli.go:1326 and cli.go:1369 to the new constructors. Update the cli `serviceSendingSource` embedding (cli.go:1386).
  6. Add internal/chatsource/boundary_test.go, copied from internal/chatservice/boundary_test.go, failing if the package imports charm.land/*, internal/app, internal/render or internal/theme.
  7. Update doc.go and docs/code-style.md:20 so app no longer claims the live adapter.

  Verify with `go build ./... && go test -race ./internal/... && go list -deps ./internal/chatsource | grep -c charm.land` (must print 0).
- Target: internal/chatsource/{contracts.go,service_source.go,irc_client.go,history_source.go,event_mapping.go,errors.go,boundary_test.go}
- Depends on: SHELL-003, SHELL-005
- Skills: architecture, clean-code-guard, refactoring-guru
- Initial-review ref: PLAN.md §9 Dependency direction and target tree (internal/chat), §10 A1

### SHELL-009 — channelState is a 28-field god struct mixing six concerns; callers in six files mutate its internals

- Severity: high
- Category: god-type
- Effort: M
- Locations: internal/app/channel_state.go:28-58, internal/app/shell.go:2209-2230, internal/app/shell.go:2298-2334, internal/app/shell.go:2404-2442, internal/app/keyboard.go:294, internal/app/keyboard.go:305, internal/app/keyboard.go:313
- Evidence:
  - Fields by concern:
    - Identity and status: name, status.
    - Timeline: messages, scrollOffset, messageFilters, revealQueue, activeOrder, activeMessages, localEchoes, unread.
    - Roster: roster.
    - Self identity: selfBadges, selfDisplayName, selfColor.
    - Composer: composerText, replyTo.
    - Send pipeline: activeSend, sendQueue, sendState, sendFeedback.
    - Broadcaster: broadcasterID, broadcasterIDRequested.
    - Live status: live, liveStatusKnown, liveSince, viewerCount.
  - `grep -n 'state\.\(messages\|activeOrder\|activeMessages\|scrollOffset\|composerText\|localEchoes\)' internal/app/*.go` outside channel_state.go finds writes and reads in shell.go (24), composer_send.go (10), command_palette.go (5), mention_autocomplete.go (3) and mock_source.go (1). keyboard.go also writes `composerText` and `replyTo` through `m.activeChannelState()` at 294/305/313.
  - Concrete invariant-carrying sites:
    - shell.go:2211-2214 clears messages, activeOrder, activeMessages and scrollOffset on CLEARCHAT, but not revealQueue or localEchoes.
    - shell.go:2329-2330 appends activeOrder and activeMessages.
    - shell.go:2416-2418 deletes from activeMessages and calls removeActiveRevealID.
    - shell.go:2437-2438 appends messages and trims.
- Problem: Feature envy and inappropriate intimacy. The invariants (activeOrder and activeMessages in sync, localEchoes pruned on trim, the scrollback limit) are enforced by callers scattered across files, not by the type. This is the core aggregate of the "Chat Timeline" context, and it should guard its own invariants.
- Recommendation:
  1. Pin first: the existing channel_state, moderation and composer tests, plus one new test in channel_state_test.go asserting that `len(activeOrder) == len(activeMessages)` and that every activeOrder id is a key of activeMessages after enqueue -> partial settle -> CLEARCHAT -> enqueue.
  2. Split into named sub-structs in the same file. This is mechanical, so let the compiler find every access:
     - `timeline chatTimeline{messages, activeOrder, activeMessages, localEchoes, revealQueue, scrollOffset, unread}`
     - `composer composerDraft{text, replyTo}`
     - `sending sendPipeline{active, queue, state, feedback}`
     - `self selfIdentity{badges, displayName, color}`
     - `broadcaster broadcasterRef{id, requested}`
     - `stream liveStatus{live, known, since, viewerCount}`

     Keep name, status, messageFilters and roster at the top level.
  3. Add intention-revealing methods on `*chatTimeline` and move logic out of shell.go:
     - `clear()` (from shell.go:2211-2214)
     - `queueReveal(id string, msg twitch.ChatMessage)` (2329-2330)
     - `settleReveal(id string) (twitch.ChatMessage, bool)` (2407-2417)
     - `appendSettled(msg twitch.ChatMessage, limit int)` (2437-2438)
     - `last(visible func(twitch.ChatMessage) bool) (twitch.ChatMessage, bool)` (continuesActiveGroup, 2606-2617)
     - `replyable(visible func(twitch.ChatMessage) bool) []twitch.ChatMessage` (replyableMessages, 2765-2781)

     Move `applyModeration(event)` (shell.go:2199) onto `*channelState`; the shell keeps only the `channels.ensure` lookup.
  4. Move the sub-structs to chat_timeline.go, composer_draft.go and send_pipeline.go once they have methods.

  Stop condition: no file other than chat_timeline.go writes `timeline.*` fields (check with `grep -n 'timeline\.\(messages\|activeOrder\|activeMessages\) *=' internal/app/*.go`).
- Target: internal/app/{channel_state.go,chat_timeline.go,composer_draft.go,send_pipeline.go}
- Depends on: SHELL-002
- Skills: refactoring-guru, code-perfection, architecture, code-complete
- Initial-review ref: PLAN.md §10 A3/A9

### SHELL-011 — Overlay exclusivity is six independent booleans, and the overlay list is repeated in eight places

- Severity: high
- Category: smell
- Effort: M
- Locations: internal/app/shell.go:130-139, internal/app/overlay.go:9-12, internal/app/overlay.go:24-60, internal/app/layout.go:112-153, internal/app/shell_view.go:26-28, internal/app/shell_view.go:52-66, internal/app/keyboard.go:16-20, internal/app/keyboard.go:174-199, internal/app/mouse.go:268-315, internal/app/paste.go:23-46
- Evidence:
  - State: palette.open, emotePicker.open, themeSettings.open, channelPicker.open, categoryPicker.open, inspectOpen (shell.go:130-139).
  - The list is repeated in:
    1. anyOverlayOpen (overlay.go:9-12)
    2. closeOtherOverlays (overlay.go:38-60)
    3. the layout switch (layout.go:120-153), whose comment at 112-118 admits the case order is the priority "when several are somehow open"
    4. viewContent (shell_view.go:26-28 for theme, 52-66 for the strips)
    5. routeKeyToOpenPanel (keyboard.go:182-197)
    6. handleOverlayMouse (mouse.go:271-315)
    7. handlePaste (paste.go:23-46)
    8. the updateTerminalEvent mouse guard (keyboard.go:16-20)
  - Orders differ: layout is palette, inspect, emote, channel, category; keys are palette, emote, theme, channel, category; paste is palette, emote, channel, category, theme.
  - The overlays are not homogeneous. themeSettings is a full-screen page (shell_view.go:24-28); the other five are strips above the composer.
  - keyboard.go:16-17 says "The theme page and category picker own the whole screen". That is wrong for the category picker, which is a strip (layout.go:146-151, shell_view.go:64-66). So while it is open, every mouse event (wheel scroll on chat, sidebar clicks) is silently swallowed.
  - The `overlayKind` type and constants already exist (overlay.go:24-34).
- Problem: Illegal states can be represented (two overlays open at once), and the lists disagree on order. Adding an overlay means editing 8 places in 6 files (shotgun surgery, an OCP violation).
- Recommendation:
  1. Pin first: keymap_coverage_test.go, the overlay/palette/picker tests, the mouse hit tests, and paste tests. Add a table test that opens each overlay through its real entry point (key or command) and asserts that exactly one of the six flags is set.
  2. Replace the six booleans with `activeOverlay overlayKind` on shellModel. Keep each overlay's state struct but delete its `open` field. Add `func (m shellModel) overlayOpen(k overlayKind) bool { return m.activeOverlay == k }` and migrate `m.palette.open` -> `m.overlayOpen(overlayPalette)` mechanically.
  3. closeOtherOverlays(keep) becomes: run theme revert if leaving theme, reset the state structs of the others, set `m.activeOverlay = keep`.
  4. Define in overlay.go:

     ```go
     type overlayPanel interface {
         kind() overlayKind
         fullScreen() bool
         tallHeight() int
         handleKey(m *shellModel, msg tea.KeyPressMsg) tea.Cmd
         handleRowClick(m *shellModel, row, contentHeight int) (tea.Cmd, bool)
         handlePaste(m *shellModel, text string) tea.Cmd
         view(m shellModel, pane paneGeometry) string
     }

     var overlayPanels = map[overlayKind]overlayPanel{...}
     ```

     tallHeight is 7, or 9 for channels; theme returns fullScreen()=true.
  5. Make anyOverlayOpen, layout overlay sizing, viewContent, routeKeyToOpenPanel, handleOverlayMouse and handlePaste dispatch through `overlayPanels[m.activeOverlay]`.
  6. In the same PR, as a separate commit (it is a behavior change): fix the mouse guard so only `fullScreen()` overlays swallow mouse input, and correct the keyboard.go:16 comment. Add a test that wheel-scrolling the chat works while the category picker is open, or document that swallowing is intended.

  Each step preserves behavior as long as at most one overlay was ever open, which closeOtherOverlays already enforces.
- Target: internal/app/overlay.go, plus one overlayPanel implementation in each overlay file
- Depends on: SHELL-013
- Skills: refactoring-guru, clean-code-guard, code-perfection
- Initial-review ref: PLAN.md §10 A10 (picker controllers)

### SHELL-007 — Moderation delivery blocks while every other stream drops, and that couples durable capture to UI speed

- Severity: medium
- Category: concurrency
- Effort: S
- Locations: internal/app/service_chat.go:277-337, internal/app/service_chat.go:279-285, internal/app/service_chat.go:312-316, internal/app/live_chat.go:918-925
- Evidence:
  - service_chat.go:313-316 is `select { case c.moderations <- e.Moderation: case <-ctx.Done(): }`. It has no `default`, so it blocks until the UI reads. The users, memberships and messages selects in the same function (318-336) all have `default:`.
  - The same goroutine calls `c.recorder.Submit(record)` for every event before UI delivery (279-285).
  - The dead LiveChatClient.emitModeration (live_chat.go:918-925) dropped instead.
  - The block is bounded only by ctx, which is cancelled on Close or Reconnect.
- Problem: While the TUI is slow (a long layout pass during a raid), a burst of more than 128 CLEARMSG/ban events stalls ServiceChatSource's event goroutine. That stalls (a) recorder Submit for every subsequent message, so durable history waits on the UI, contrary to PLAN A4 ("separate UI drop policy from capture contract"), and (b) the chatservice output channel. The policy is undocumented. needs-check: blocking may be intended so deleted text never stays visible, but nothing says so.
- Recommendation:
  1. Decide the policy and write it in a comment above the select. Recommended: keep moderation lossless for the UI without blocking capture, by moving UI delivery off the capture goroutine or by using a bounded wait (`time.After(moderationDeliveryTimeout)`, e.g. 250ms) that counts timeouts into `c.dropped`.
  2. Add `func offer[T any](ctx context.Context, ch chan<- T, v T) bool` (a non-blocking send that reports delivery) in service_chat.go, and use it for users, memberships and messages, so all policies read at one glance.
  3. Test in service_chat_test.go: construct a ServiceChatSource whose moderations channel is never read, feed 129 moderation events plus one message through `handle`, and assert that handle returns within 100ms per event and that recorder.Submit saw all 130 records.
- Target: internal/app/service_chat.go (later internal/chatsource)
- Depends on: none
- Skills: rust-systems-contracts, clean-code-guard
- Initial-review ref: PLAN.md §10 A4

### SHELL-028 — ServiceIRCClient.readerChanged runs blocking network joins on chatservice's event goroutine, with a context Close never cancels (new)

- Severity: medium
- Category: concurrency
- Effort: S
- Locations: internal/app/service_irc.go:22, internal/app/service_irc.go:26, internal/app/service_irc.go:36-58, internal/chatservice/service.go:126-127, internal/chatservice/service.go:134-137, internal/chatservice/service.go:247-249, internal/app/service_chat.go:43-44, internal/app/service_chat.go:200-220
- Evidence:
  - chatservice calls `s.config.ReaderChanged(client)` synchronously: in Run before starting the run goroutine (service.go:126-127), inside `run` after a reconnect (247-249), and in run's deferred cleanup (134-137).
  - readerChanged performs `joiner.Join` and `joiner.Depart` for every runtime channel under `context.WithTimeout(c.parent, 30*time.Second)` (service_irc.go:49).
  - `c.parent` is the constructor's ctx (service_irc.go:26), not ServiceChatSource's `parent`/lifetime context (service_chat.go:43-44), which `Close` cancels through `lifetimeCancel` (service_chat.go:206).
  - `Close` then waits `<-done` for the loop goroutine, which drains `events` until chatservice's run returns (service_chat.go:161-163, 217-219).
- Problem: After a reconnect with N runtime-joined channels, chatservice stops delivering events until all joins finish or 30s elapse. During shutdown, `Close` can wait up to 30s on joins against a dying transport, because their context is not cancelled. needs-check: whether `irc.Client.Join` returns promptly once the transport closes; if it does, the shutdown half is mitigated, but the event stall on reconnect remains.
- Recommendation:
  1. Use the source's lifetime: replace `parent: ctx` with deriving from `source.parent` after construction. Simplest: add a `lifetime context.Context` field set to `source.parent` at service_irc.go:33, and use it in readerChanged.
  2. Make the replay asynchronous and owned. readerChanged records the new transport under the lock, then starts one goroutine (tracked by a `sync.WaitGroup` that Close waits on) that performs the joins and parts in sorted order. Rejoin errors go to SHELL-008's reporting.
  3. Replace the `30*time.Second` literal with a named const `rejoinTimeout`.
  4. Test: a fake ChannelJoiner whose Join blocks until ctx is done. Assert that `Close()` returns within 1s, and that events keep flowing while the join is pending.
- Target: internal/app/service_irc.go (later internal/chatsource/irc_client.go)
- Depends on: none
- Skills: rust-systems-contracts, clean-code-guard, golang-concurrency
- Initial-review ref: PLAN.md §8 Resource ownership and failure policy

### SHELL-008 — ServiceIRCClient fields shadow the embedded ServiceChatSource, rejoin errors are swallowed, and join/part delta logic is duplicated

- Severity: medium
- Category: error-handling
- Effort: S
- Locations: internal/app/service_irc.go:17-23, internal/app/service_irc.go:36-58, internal/app/service_irc.go:67-81, internal/app/service_chat.go:20, internal/app/service_chat.go:30, internal/app/service_chat.go:35, internal/app/live_chat.go:281-339
- Evidence:
  - ServiceIRCClient embeds `*ServiceChatSource` and declares its own `mu sync.RWMutex`, `transport twitch.ChatClient` and `parent context.Context`. ServiceChatSource already has `parent context.Context` (20), `mu sync.Mutex` (30) and `transport string` (35), so `c.transport` and `c.mu` mean different things depending on the receiver type.
  - readerChanged discards errors with `_ = joiner.Join(ctx, channel)` (52) and `_ = joiner.Depart(ctx, channel)` (55). It also iterates maps in random order, while the dead LiveChatClient.replayRuntimeChannels sorted channels and logged failures (live_chat.go:307-339).
  - The production adapters take no debug logger, so a failed rejoin is invisible both in the UI and in `--debug` logs. The shell's own debugChannelJoinFailed (debug.go:69) only covers user-initiated joins.
- Problem: Shadowing invites locking the wrong mutex. A failed rejoin after a reconnect is invisible: the sidebar shows a connected channel that receives nothing.
- Recommendation:
  1. Smallest step: rename the IRC fields to `ircMu`, `ircTransport` and `lifetime` (the last one per SHELL-028). Better, replace the embedding with a named field `source *ServiceChatSource` and explicit delegating methods (Messages, ConnectionStates, Moderations, UserStates, Memberships, DroppedMessages, Reconnect, Close, Identity). The cli `serviceSendingSource` embedding (cli.go:1386) is unaffected.
  2. Extract `type runtimeChannels struct{ mu sync.Mutex; joined, parted map[string]bool }` with `recordJoin(ch)`, `recordPart(ch)` and `snapshot() (joined, parted []string)` (both sorted with `slices.Sorted(maps.Keys(...))`) into chat_runtime_channels.go. Use it from ServiceIRCClient.
  3. In readerChanged (or SHELL-028's replay goroutine), collect Join/Depart errors and emit `ConnectionState{Status: ConnectionFailed, Channel: ch, Detail: "rejoin failed: " + credentialSafeDetail(err), Err: err, At: time.Now()}` through `source.emitState`, so the sidebar shows it.
  4. Add an optional `debuglog.Logger` to NewServiceIRCClient (variadic option or a field set by cli/dependencies.go:53, which already has `logger` in scope). Log `live_chat.rejoin_failed` with the channel and the redacted error.
  5. Test: a fake joiner whose Join fails for one channel. Trigger readerChanged with a new reader, and assert that a ConnectionFailed state for that channel arrives on ConnectionStates().
- Target: internal/app/service_irc.go, new internal/app/chat_runtime_channels.go (later internal/chatsource)
- Depends on: SHELL-028 (shares readerChanged)
- Skills: clean-code-guard, code-perfection, rust-systems-contracts
- Initial-review ref: new (absorbs the valid part of rejected SHELL-025)

### SHELL-005 — Recorder capabilities are found through anonymous interface assertions; failures are silently dropped when a capability is missing

- Severity: medium
- Category: smell
- Effort: S
- Locations: internal/app/recording.go:11-18, internal/app/service_chat.go:229-233, internal/app/service_chat.go:253-266, internal/app/service_chat.go:356-367, internal/app/live_chat.go:523-531, internal/app/live_chat.go:1199-1206, internal/history/attachment.go:223-310
- Evidence:
  - The anonymous assertions are `c.recorder.(interface{ Fail(error) })` (service_chat.go:230), `interface{ Loss(context.Context, time.Time, time.Time, uint64) error }` (service_chat.go:255), and `interface{ ChannelLost(context.Context, string, time.Time) error }` (service_chat.go:357). The same pattern repeats in dead code at live_chat.go:523 and 1201.
  - The only production implementer, `*history.Attachment`, implements all of them: Errors:62, Submit:64, Ready:223, Lost:247, Loss:265, Fail:289, ChannelLost:310.
  - Fallbacks are inconsistent:
    - setCaptureSelected falls back to `Lost` when ChannelLost is missing (363-367).
    - The upstream_overflow gap records nothing when Loss is missing (254-261).
    - captureFailure drops the error entirely when Fail is missing (229-233).
    - The dead LiveChatClient instead reported recorder failure as a `ConnectionConnected` state (live_chat.go:1205). That would overwrite a Failed or Disconnected status, and is a pattern that must not be copied.
- Problem: The real recorder contract is spread across ad-hoc assertions the compiler cannot check. Any new recorder (or test fake) lacking Fail or Loss silently loses error reports and coverage gaps: a swallowed error on a data-loss path. There is no second production implementer, so the optionality is speculative (YAGNI). Production impact today is nil because Attachment implements everything, so this is a latent contract hole.
- Recommendation:
  1. Pin first in service_chat_test.go:
     - an upstream_overflow gap calls `Loss(since, at, lost)`
     - `PartChannel` calls `ChannelLost(channel, at)`
     - a recorder whose `Ready` returns an error leads to `Fail(err)` being called
  2. Extend ChatRecorder in recording.go (later chatsource/contracts.go) to `Submit; Errors; Ready; Lost; Loss(ctx context.Context, since, at time.Time, lost uint64) error; ChannelLost(ctx context.Context, channel string, at time.Time) error; Fail(error)`, and document in the godoc that Fail must eventually surface on Errors().
  3. Add `var _ app.ChatRecorder = (*history.Attachment)(nil)` in a test in package `history_test` or `cli`. The history package must not import app in production code.
  4. Replace every anonymous assertion with direct calls and delete the fallback branches (service_chat.go:255-261, 357-367, 230). Update the test fakes implementing ChatRecorder (`grep -ln 'Submit(.*automation.Record' internal/*/*_test.go`).
  5. Keep recorder health off ConnectionState entirely. The shell already shows HISTORY ERROR via recorderErrorMsg (recording.go:20-39, shell.go:907-910).
- Target: internal/app/recording.go, service_chat.go (later internal/chatsource/contracts.go)
- Depends on: none
- Skills: clean-code-guard, code-complete, rust-systems-contracts
- Initial-review ref: PLAN.md §9 Ports/LSP; §8 Resource ownership and failure policy (absorbs SHELL-024)

### SHELL-006 — ServiceChatSource.handle is a 106-line nested switch keyed on the magic string "upstream_overflow"

- Severity: medium
- Category: smell
- Effort: S
- Locations: internal/app/service_chat.go:234-339, internal/app/service_chat.go:247, internal/app/service_chat.go:254, internal/app/service_chat.go:269, internal/chatservice/service.go:193, internal/cli/record.go:211, internal/cli/consume.go:141, internal/history/attachment.go:275
- Evidence: handle has an outer switch on chatservice.Kind (5 cases) and an inner switch on twitch.EventKind (8 cases), each with recorder side effects and locking. The literal "upstream_overflow" appears 3 times in handle, once each in record.go:211, consume.go:141 and history/attachment.go:275, and chatservice emits it as a bare string at service.go:193.
- Problem: A long method with cyclomatic complexity well above 10. Gap semantics depend on a stringly-typed reason that 4 packages must spell identically, and a typo compiles silently and flips Connected vs Reconnecting status (service_chat.go:268-271).
- Recommendation:
  1. Characterization first: service_chat_test.go cases for each Kind (Ready, Gap with overflow and non-overflow reasons, Failed, Unavailable, Received) and each inner EventKind (connection, roomstate first and second time, message, notice, usernotice, moderation, userstate, membership). Assert the emitted ConnectionState, the channel deliveries and the recorder calls.
  2. In internal/chatservice/service.go add `const GapReasonUpstreamOverflow = "upstream_overflow"` and use it at service.go:193, the 3 service_chat.go sites, record.go:211 and consume.go:141. history/attachment.go:275 writes a Gap.Cause persisted to SQLite: keep its literal, or add `history.GapCauseUpstreamOverflow` with the same value. Do not make history import chatservice.
  3. Split handle into `handleReady(ctx, event)`, `handleGap(ctx, event)`, `handleReceived(ctx, event)`. Inside handleReceived, extract `recordReceived(event)` (279-285), `markRoomReady(ctx, e, at)` (290-303) and `deliverTwitchEvent(ctx, e twitch.Event)` (304-337).
- Target: internal/app/service_chat.go (later internal/chatsource), internal/chatservice/service.go
- Depends on: none
- Skills: code-perfection, refactoring-guru, code-complete
- Initial-review ref: new

### SHELL-010 — The message ingestion, reveal and moderation pipeline is application logic embedded in the Tea model

- Severity: medium
- Category: ddd
- Effort: L
- Locations: internal/app/shell.go:2192-2272, internal/app/shell.go:2274-2334, internal/app/shell.go:2398-2470, internal/app/shell.go:2545-2559, internal/app/shell.go:742-785
- Evidence:
  - ingestMessage (2286) runs enqueue -> activity -> notify.
  - enqueueMessage (2298-2334) mixes local-echo removal, byte metrics, channel routing, scroll preservation, layout measurement (2317-2318) and reveal queueing.
  - completeReveals (2404-2423) recomputes `chatRowCount(m.layout())` around every completed reveal.
  - The mockAnimationTickMsg handler (757-782) walks every channel's revealQueue.
  - applyUserState (2238-2272) calls `roster.observeMessage` and then decrements `entry.Messages` to undo the side effect (2267-2271).
- Problem: Domain rules (moderation redaction, local-echo replacement, self-identity tracking, scrollback) can only be tested through the full UI model and depend on layout. The observe-then-undo in applyUserState misuses an API to get a side effect (temporal coupling).
- Recommendation:
  1. Pin with moderation_test.go, shell_model_test.go and the ingestion tests (`go test ./internal/app/ -run 'Moderation|Ingest|Reveal|UserState'`).
  2. Add `func (r *chatterRoster) observeSelf(login, displayName, color string, badges []twitch.Badge, at time.Time)` in roster.go, which records identity without incrementing Messages. Use it in applyUserState and delete the decrement at 2267-2271. Add a roster test that observeSelf leaves Messages at 0.
  3. Introduce `chatTimelineService` in chat_ingest.go (later `internal/app/chatcore`) with:
     - `Ingest(msg twitch.ChatMessage, view timelineView) ingestResult` (fields: revealQueued, settled bool; notify *SystemNotification)
     - `AdvanceReveals(view timelineView) (changed bool)`
     - `ApplyModeration(event twitch.ModerationEvent)`
     - `ApplyUserState(state twitch.UserState, fallbackLogin string, now time.Time)`

     `timelineView` is a small interface the shell implements, which keeps layout out of the service: `rowCount() int; contentWidth() int; renderRows(msg twitch.ChatMessage, continues bool) []render.Row`.
  4. Keep tea.Cmd creation (scheduleRevealTick, the notifier command) in the shell, driven by ingestResult.
- Target: internal/app/chat_ingest.go (later internal/app/chatcore), roster.go
- Depends on: SHELL-009
- Skills: architecture, refactoring-guru, clean-code-guard
- Initial-review ref: PLAN.md §10 A10 ("mixed ... application decisions")

### SHELL-013 — shellLayout has 35 fields with eight (height, contentHeight, framed) data clumps

- Severity: medium
- Category: smell
- Effort: M
- Locations: internal/app/layout.go:16-52, internal/app/layout.go:112-153, internal/app/layout.go:163, internal/app/layout.go:167-178, internal/app/layout.go:202-227
- Evidence:
  - Triples exist for inspect, palette, emotePicker, channelPicker, categoryPicker, streamInfo and misc, plus chat (chatHeight/chatContentHeight/chatFramed): 8 clumps, 35 fields in total.
  - `overlayPaneSize{height, framed, contentHeight}` (layout.go:223-227) already models the clump, but it is copied out field by field in every switch arm (layout.go:122-151, 169-178).
  - The `used` sum (layout.go:163) lists every overlay height by hand.
- Problem: Data clumps and shotgun surgery. A new overlay or tab adds 3 fields, a switch arm and a term in `used`. Only one overlay is ever sized (comment at layout.go:112-118) and only one body tab is shown, so the per-overlay fields are redundant.
- Recommendation:
  1. Pin with pane_size_test.go, the layout/golden tests in shell_test.go and screenshot_test.go.
  2. Rename overlayPaneSize to paneGeometry.
  3. Replace the five overlay triples with `overlay paneGeometry; overlayKind overlayKind`, and the streamInfo/misc triples with `body paneGeometry; bodyTab shellTab`.
  4. Replace `used` with `tabBarHeight + statusHeight + chatHeight + overlay.height + composerHeight + helpHeight`.
  5. For the transition, add accessors such as `func (l shellLayout) paletteGeometry() paneGeometry { if l.overlayKind == overlayPalette { return l.overlay }; return paneGeometry{} }`. Migrate callers in shell_view.go, mouse.go, command_palette.go, emote_picker.go, channel_picker.go, category_picker.go, inspect.go, stream_info.go and misc.go (find them with `grep -n 'layout\.\(palette\|inspect\|emotePicker\|channelPicker\|categoryPicker\|streamInfo\|misc\)' internal/app/*.go`), then delete the accessors.
- Target: internal/app/layout.go
- Depends on: none
- Skills: code-perfection, refactoring-guru
- Initial-review ref: new

### SHELL-014 — Hot path: scroll clamping and reveal settling rebuild the whole backlog's row blocks several times per message

- Severity: medium
- Category: performance
- Effort: M
- Locations: internal/app/shell.go:2066-2085, internal/app/shell.go:1488-1498, internal/app/shell.go:1515-1559, internal/app/shell.go:2404-2423, internal/app/shell.go:2425-2442, internal/app/shell.go:651, internal/app/shell.go:662, internal/app/shell.go:773, docs/tui-performance.md:55
- Evidence:
  - clampScroll (2066) always calls maxScrollOffset, which calls `layout()` and `chatRowCount(layout)`, which calls visibleChatRowBlocks. That allocates a block per retained message, calls authorMeta (a roster lookup) per message, and does a rowCache lookup per message.
  - clampScroll runs after every chat message (651, 662) and every reveal tick (773), and from 30 other call sites (keyboard, command_palette, leader, sidebar, tabs, ...).
  - completeReveals and appendStaticMessage call chatRowCount twice more per message when scrolled (2414/2420, 2432/2440).
  - View calls it again through visibleChatRows (1058).
  - docs/tui-performance.md:55 measured visibleChatRowBlocks at about 28% cumulative CPU and 55% of allocations.
  - clampScroll can only change a non-zero scrollOffset: with offset 0, the clamp to `[0, maxScroll]` is a no-op because maxScroll >= 0.
- Problem: Per-message cost grows linearly with scrollback (up to the limit plus 128 margin), multiplied by several calls per Update, and competes with rendering during raids. PLAN A20 asked to measure first, and the measurement exists.
- Recommendation:
  1. Quick win: add `if active.scrollOffset == 0 { return }` at the top of clampScroll, after reading `active`. This preserves behavior, as argued in Evidence. Pin with the scroll tests (`go test ./internal/app/ -run Scroll`) and the workload benchmark in workload_bench_test.go before and after (`go test -run '^$' -bench . -benchmem ./internal/app/ | tee before.txt`, then benchstat).
  2. Add BenchmarkIngestScrolled in workload_bench_test.go: a 1000-message backlog, scrollOffset > 0, 100 ingests.
  3. In completeReveals, compute beforeRows once before the loop and afterRows once after it, and adjust scrollOffset by the total delta.
  4. Add a monotonically increasing `version uint64` to chatTimeline (SHELL-009), bumped on every mutation. Memoize chatRowCount in a pointer-held cache, like rowCache, keyed by {channel, timeline version, chatRenderParams, messageFilters snapshot, content width, authorMeta minute}.
  5. Call clampScroll once at the end of the router (SHELL-021) instead of inside each handler.

  Acceptance: allocs/op for BenchmarkIngestScrolled drop at least 3x, with identical golden output.
- Target: internal/app/{scroll.go,chat_view.go,chat_row_cache.go,reveal.go}
- Depends on: SHELL-009 (steps 4-5 only)
- Skills: performance-engineering, performance-optimization, code-complete
- Initial-review ref: PLAN.md §10 A20; docs/tui-performance.md

### SHELL-019 — Line editing is reimplemented four times; none is grapheme-aware on backspace, and caps and sanitizing are inconsistent

- Severity: medium
- Category: correctness
- Effort: M
- Locations: internal/app/shell.go:2663-2719, internal/app/keyboard.go:303-314, internal/app/misc.go:170-193, internal/app/stream_info.go:280-300, internal/app/filter_list.go:56-80, internal/app/paste.go:39-42, internal/app/command_palette_test.go:76-90
- Evidence:
  - **Composer.** insertComposerText (2663-2689) strips C0/DEL, collapses CR/LF, and caps at `twitch.MaxChatMessageRunes` on a grapheme-cluster boundary (2695). But deleteComposerRune drops one rune (`runes[:len(runes)-1]`, 2717-2718), so backspace on "👍🏽" leaves "👍", and on a ZWJ family it leaves a broken sequence. The space key appends directly (`composerText += " "`, keyboard.go:313) and bypasses the 500-rune cap; ctrl+u writes directly too (305).
  - **filterList** (palette, emote, channel and category pickers): deleteRune also removes one rune (filter_list.go:69-75). The palette test at command_palette_test.go:76-80 uses "🎉", a single rune, so it does not prove grapheme handling. The previous reviewer's claim that the palette removes a whole cluster is wrong.
  - **Misc and streamInfo edit buffers:** backspace trims one rune with `utf8.DecodeLastRuneInString` (misc.go:180-184, stream_info.go:287-291). Typed text (`msg.Text`) and pastes (paste.go:40-42) are appended with no length cap, and the typed-key path has no control filtering (the paste path is filtered at paste.go:14-22).
  - The space key is special-cased in 3 places (keyboard.go:311-314, misc.go:185-186, stream_info.go:292-293).
- Problem: The same user action behaves differently by widget, the 500-rune composer contract can be exceeded, and the knowledge of what an editable line is (sanitize, cap, backspace unit) is duplicated four times. This violates the transferable UTF-8 safety principle from rust-systems-contracts.
- Recommendation:
  1. Create internal/app/line_editor.go with:

     ```go
     type lineEditor struct {
         text     string
         maxRunes int // 0 = unlimited
     }
     ```

     Methods:
     - `Insert(s string) (capped bool)`: collapse CR/LF/TAB to space, drop other C0/DEL, cap with truncateRunesAtClusterBoundary.
     - `Backspace()`: remove the last grapheme via `uniseg.NewGraphemes`, or `uniseg.FirstGraphemeClusterInString` iterated.
     - `Clear()` and `String()`.
  2. Pin current behavior per widget with table tests first (composer, palette, misc, streamInfo).
  3. In a separate commit (a behavior change), switch all four to lineEditor. Add tests for "👍🏽", "👨‍👩‍👧" and "🇺🇦" backspace, and for space at 500 runes in the composer.
  4. Use lineEditor for composerDraft (SHELL-009), streamMarkersState.editBuffer (maxRunes 140, the Helix Create Stream Marker description limit; needs-check against the current Helix docs), streamInfo.editBuffer (title limit 140; needs-check) and filterList.query.
  5. Delete deleteComposerRune and the duplicated "space" cases. Route space through Insert(" ").
- Target: internal/app/line_editor.go
- Depends on: SHELL-009 (for the composerDraft wiring only)
- Skills: rust-systems-contracts, clean-code-guard, code-complete, security-and-hardening
- Initial-review ref: PLAN.md §10 A18 (hostile chat controls)

### SHELL-018 — Test-only nil fallbacks in production code hide constructor invariants

- Severity: medium
- Category: test
- Effort: S
- Locations: internal/app/shell.go:1730-1746, internal/app/request_context.go:17-28, internal/app/shell.go:2378-2387, internal/app/shell.go:1188-1192, internal/app/shell.go:2601-2605, internal/app/shell.go:2627-2636, internal/app/shell.go:2448-2451
- Evidence:
  - activeChannelState lazily builds a "chat" channel set when `m.channels == nil`, and its comment says this exists for "Tests that build a shellModel directly" (1730-1738). activeChannelName returns "chat" when nil (1742-1744).
  - lifetimeContext falls back to Background for the same reason (request_context.go:17-28).
  - messageTargetsActiveChannel (2383) and revealQueueStates (2449) have nil-channels branches.
  - activeChatterLabel (1190), continuesActiveGroup (2603) and authorMeta (2634) check `state == nil`, although activeChannelState never returns nil.
  - activeChannelState has a pointer receiver but is called from value receivers (statusLine 888, activeChatterLabel, continuesActiveGroup, authorMeta). If the fallback ever ran there, it would build the set into a throwaway copy.
  - Only 5 `shellModel{...}` literals exist in tests: visual_polish_test.go (2), status_metrics_test.go (2), workload_bench_test.go (1).
- Problem: Production code carries branches that exist only for tests (trust the contract inside the boundary). The mutate-a-copy pattern is a latent bug.
- Recommendation:
  1. Add `func newTestShellModel(t testing.TB, mutate ...func(*shellModel)) shellModel` in a new helpers_test.go, calling `newShellModel("chat", config.Default(), nil)`. Migrate the 5 literals (`grep -n 'shellModel{' internal/app/*_test.go`).
  2. Set `lifetime: context.Background()` in newShellModel. RunClientWithOptions and RunMockWithOptions already override it (or will, per SHELL-027). lifetimeContext then returns `m.lifetime` directly; keep the method as a one-liner or inline it.
  3. Make activeChannelState a value receiver, `func (m shellModel) activeChannelState() *channelState { return m.channels.activeState() }`. activeChannelName returns `m.channels.activeName()`. Delete the nil checks at 1190, 2383-2385, 2449-2451, 2603 and 2634.
  4. Gate: `go test -race ./internal/app/`.
- Target: internal/app/model.go, request_context.go, helpers_test.go
- Depends on: none
- Skills: clean-code-guard, code-complete
- Initial-review ref: new

### SHELL-020 — misc.go is the Stream Markers feature under a junk-drawer name

- Severity: medium
- Category: ddd
- Effort: S
- Locations: internal/app/misc.go:14-36, internal/app/misc.go:53-136, internal/app/shell.go:137, internal/app/shell.go:157, internal/app/shell.go:305, internal/app/shell_view.go:49-51
- Evidence:
  - miscState's own doc says it "drives the Misc tab: a list of the broadcaster's own stream markers" (misc.go:19-22), and miscPaneHeader is " Misc: Stream Markers" (misc.go:16).
  - Every identifier is misc*: miscMarkersLoadedMsg, applyMiscLoaded, applyMiscMarkerCreated, handleMiscKey, miscView, scheduleMiscLoad, tabMisc, layout.misc*.
  - selfBroadcasterID is a loose root field (shell.go:157) shared with Stream Info, channel metrics and the channel picker.
- Problem: "Misc" carries no domain meaning (ubiquitous language), so code search for "marker" misses half the feature.
- Recommendation:
  1. Internal renames only. Keep the user-visible tab label and the alt+3 shortcut unchanged.

     | From | To |
     | --- | --- |
     | misc.go | stream_markers.go |
     | miscState | streamMarkersState |
     | m.misc | m.markers |
     | miscMarkersLoadedMsg | streamMarkersLoadedMsg |
     | miscMarkerCreatedMsg | streamMarkerCreatedMsg |
     | applyMiscLoaded | applyStreamMarkersLoaded |
     | applyMiscMarkerCreated | applyStreamMarkerCreated |
     | handleMiscKey | handleStreamMarkersKey |
     | miscView | streamMarkersView |
     | scheduleMiscLoad | scheduleStreamMarkersLoad |
     | tabMisc | tabMarkers |
     | misc_test.go | stream_markers_test.go |

     layout.misc* becomes body geometry with SHELL-013.
  2. Group `selfBroadcasterID` into `selfBroadcaster struct{ id string }`, declared in broadcaster.go.
  3. Verify with `go build ./... && go test ./internal/app/`. The only test edits allowed are identifier renames.
- Target: internal/app/stream_markers.go, broadcaster.go
- Depends on: none
- Skills: refactoring-guru, code-perfection, architecture
- Initial-review ref: new

### SHELL-031 — The Helix command plumbing (timeout, capture, resolve broadcaster, call) is copy-pasted across seven commands, with five copies of the same 5s timeout (new)

- Severity: medium
- Category: duplication
- Effort: S
- Locations: internal/app/request_context.go:15, internal/app/misc.go:15, internal/app/misc.go:53-85, internal/app/misc.go:108-136, internal/app/stream_info.go:16, internal/app/stream_info.go:100-103, internal/app/stream_info.go:161, internal/app/category_picker.go:14, internal/app/category_picker.go:160, internal/app/channel_picker.go:14, internal/app/channel_picker.go:83-85, internal/app/clip.go:16, internal/app/clip.go:152-155, internal/app/channel_metrics.go:54-57, internal/app/broadcaster.go:33-42
- Evidence:
  - `twitchRequestTimeout = 5 * time.Second` (request_context.go:15) is re-declared as miscRequestTimeout (misc.go:15), streamInfoRequestTimeout (stream_info.go:16), categoryPickerRequestTimeout (category_picker.go:14), channelPickerRequestTimeout (channel_picker.go:14) and clipRequestTimeout (clip.go:16). All are 5s.
  - The sequence "capture services/username/knownID, then lifetimeContext, then WithTimeout, then resolveBroadcasterID, then the Helix call, then wrap the result in a msg" repeats at misc.go:71-74 and 123-126, stream_info.go:100-103, channel_picker.go:83-85, clip.go:152-155 and channel_metrics.go:54-57.
  - clip.go:155 passes the *channel* login, not the self username, to resolveBroadcasterID, so the helper must take the login explicitly.
- Problem: Duplicated knowledge. Changing the timeout policy (or adding tracing or cancellation) means editing 7 places, and the per-feature constants can drift silently.
- Recommendation:
  1. Delete the five per-feature timeout constants and use twitchRequestTimeout everywhere. This is a pure rename because all are 5s.
  2. In broadcaster.go add:

     ```go
     func (m shellModel) helixCommand(login string, call func(ctx context.Context, broadcasterID string) tea.Msg, onErr func(error) tea.Msg) tea.Cmd
     ```

     It captures `m.services.userLookup`, `m.selfBroadcaster.id` (only when login equals the configured username) and `m.lifetimeContext()`, applies twitchRequestTimeout, resolves the ID, then calls `call`. Rewrite scheduleMiscLoad, scheduleCreateMarker, the stream_info load/save commands, the channel picker followed-channels lookup, clip creation and channel metrics on top of it, one per commit.
  3. Pin with the existing misc, stream_info, clip, channel_picker and channel_metrics tests, which must pass unchanged.
- Target: internal/app/broadcaster.go (+ call sites)
- Depends on: SHELL-020 (rename first to avoid conflicts)
- Skills: clean-code-guard, refactoring-guru, code-perfection
- Initial-review ref: new

### SHELL-021 — Central message routing forces shell.go edits for every async feature; handlers mix value and pointer conventions

- Severity: medium
- Category: god-file
- Effort: M
- Locations: internal/app/shell.go:608-626, internal/app/shell.go:636-705, internal/app/shell.go:742-785, internal/app/shell.go:792-843, internal/app/keyboard.go:7-38
- Evidence:
  - Update special-cases recorderErrorMsg and then chains 4 handlers.
  - updateAsyncResults has 14 arms (not 17), for messages owned by other files: composerSendCompletedMsg, reconnectCompletedMsg, streamStatusResolvedMsg, channelMetricsResolvedMsg, broadcasterIDResolvedMsg, emoteIndexResolvedMsg, followedChannelsResolvedMsg, streamInfoLoadedMsg, streamInfoSavedMsg, categoryPickerDebounceMsg, categoryPickerResultsMsg, miscMarkersLoadedMsg, miscMarkerCreatedMsg, clipCreatedMsg.
  - Return conventions are mixed:
    - value-returning `applyX(msg) shellModel` (816, 827-841)
    - mutate and return `*m` (798-799, 818-825)
    - withAsyncAssetCommands (818-819)
  - Every handler has the signature `func (m *shellModel) ...(msg) (shellModel, tea.Cmd, bool)`.
  - The streamStatusResolvedMsg arm embeds its error-streak logic inline (800-813) instead of living in its feature file.
- Problem: Shotgun surgery and an OCP violation: every Helix-backed feature edits shell.go. The mixed conventions make it unclear which mutation survives.
- Recommendation:
  1. Standardize on one internal convention: feature handlers are `func (m *shellModel) onX(msg XMsg) tea.Cmd` and mutate in place. Update does `mm := m; cmd, _ := mm.route(msg); return mm, cmd`.
  2. Convert the value-returning appliers (applyChannelMetrics, applyStreamInfoLoaded, applyStreamInfoSaved, applyCategoryPickerResults, applyMiscLoaded, applyMiscMarkerCreated, applyClipCreated, completeComposerSend, applyCategoryPickerDebounce) to pointer mutators returning only tea.Cmd. Move the streamStatusResolvedMsg arm body into stream_status.go as `onStreamStatusResolved`.
  3. In update.go keep `route` as one flat type switch, one line per message type (`case clipCreatedMsg: return m.onClipCreated(msg), true`). Later, components (SHELL-001) expose `update(msg) (handled bool, cmd tea.Cmd)` and route iterates them.
  4. Run clampScroll (SHELL-014 step 5) and withAsyncAssetCommands once at the end of route, not per arm.
  5. Pin with shell_model_test.go and the full app suite. There is no behavior change.
- Target: internal/app/update.go + feature files
- Depends on: SHELL-002
- Skills: refactoring-guru, clean-code-guard, architecture
- Initial-review ref: PLAN.md §10 A10

### SHELL-022 — statusLine is a 90-line method reading a dozen state sources, with 11 width thresholds

- Severity: medium
- Category: smell
- Effort: S
- Locations: internal/app/shell.go:869-973
- Evidence: statusLine (883) reads:
  - recorder/recorderError (907-913)
  - channels and the active state (888-889)
  - metrics via statusMetricParts/metricsNow
  - droppedMessageCount, pendingClearChat, lastSystemNotification, messageFilters
  - sendFeedback/status.Detail
  - focusName and animationMode (967)

  It uses two closures (appendSegments, appendSeparated) and the 11 statusWidth* constants (870-880). The comment at 896-898 promises output byte-identical to a historical plain-text assembly.
- Problem: Long method plus feature envy. Testing the status bar needs the whole root model, and it cannot be golden-tested in isolation.
- Recommendation:
  1. Golden test first: render statusLine for widths {20, 34, 42, 46, 50, 58, 60, 64, 96, 112} across a few states (recording, recorder error, live, dropped > 0, pendingClear, notification, filters active), and store the output under testdata/status_line/*.golden.
  2. Define `type statusSnapshot struct{ recording bool; recorderErr error; metrics []statusMetric; live bool; channel string; status ConnectionStatus; detail string; channelCount, unread int; dropped uint64; pendingClear bool; notification string; filterSummary, sendFeedback, focus, animation string }` and `func (m shellModel) statusSnapshot() statusSnapshot`.
  3. Make `renderStatusBar(s statusSnapshot, width int, tokens theme.Tokens) string` a pure function in status_line.go. Split it into segment builders: recorderSegment, metricsSegment, channelSegment, alertSegments, detailSegment, focusSegment.
  4. The goldens must stay byte-identical.
- Target: internal/app/status_line.go
- Depends on: SHELL-002
- Skills: code-perfection, refactoring-guru, code-complete
- Initial-review ref: new

### SHELL-027 — The mock chat source is wired into the model instead of being a ChatSource, and the program bootstrap is duplicated between live and mock

- Severity: medium
- Category: duplication
- Effort: M
- Locations: internal/app/shell.go:108-111, internal/app/shell.go:385-389, internal/app/shell.go:638-653, internal/app/shell.go:2087-2101, internal/app/mock_source.go:31-58, internal/app/mock_source.go:86, internal/app/shell.go:437-479
- Evidence:
  - shellModel carries mock-only state, `incoming` and `nextIncoming` (109-110). mockIncomingMessageMsg (385) is handled in updateChatStream (638-653) and scheduled by nextIncomingCommand (2087). mock_source.go:86 fills `model.incoming`.
  - RunMockWithOptions (mock_source.go:31-58) repeats RunClientWithOptions' bootstrap (non-interactive print, default notifier, splashDeadline, terminalOutput, programOptions) but never sets `model.lifetime`, so every Helix/notification command in mock mode runs on context.Background() via lifetimeContext.
  - It also ignores every ClientOptions field except DebugLogger, SystemNotifier and Context.
  - FakeChatClient (fake_chat.go) already implements ChatSource.
- Problem: The UI model contains a demo data source (mixed responsibilities). The two bootstrap paths have already diverged: mock mode has no lifetime cancellation, which leaves PLAN A7 open for mock mode.
- Recommendation:
  1. Extract `func runShell(w io.Writer, model shellModel, opts ClientOptions) error` in run.go, containing the interactive check and print, the notifier default, splash, the lifetime context and `program.Run`. Call it from both RunClientWithOptions and RunMockWithOptions. This alone fixes the missing lifetime (a behavior change, so make it its own commit, with a test that mock-mode commands observe cancellation).
  2. Implement `mockChatSource` in mock_source.go, satisfying ChatSource (and ChatClient for Send echo): a goroutine emits incomingMockMessages on Messages() every mockIncomingDelay and stops on Close. Inject the clock for tests.
  3. Delete `incoming`, `nextIncoming`, mockIncomingMessageMsg and nextIncomingCommand from the model.
  4. Pin with the mock-mode golden/splash tests and the "stale scheduled tick dropped" test (shell.go:639-643 semantics). Tests that drive mockIncomingMessageMsg directly (`grep -n mockIncomingMessageMsg internal/app/*_test.go`) must be rewritten to feed the mock source. Mark needs-check if one relies on exact tick indices.
- Target: internal/app/mock_source.go, run.go
- Depends on: SHELL-002
- Skills: refactoring-guru, architecture, rust-linux-apps
- Initial-review ref: PLAN.md §10 A7 (root context, clean terminal restore)

### SHELL-029 — Test doubles and test-only constructors ship in production files (new)

- Severity: low
- Category: test
- Effort: S
- Locations: internal/app/fake_chat.go:16-177, internal/app/shell.go:544-546, internal/app/mock_source.go:60-62, internal/app/shell.go:1500-1513, internal/cli/cli_test.go:1155, internal/cli/cli_test.go:1321, internal/cli/cli_test.go:1369
- Evidence:
  - `FakeChatClient` and `NewFakeChatClient` are exported from a non-test file. They are referenced only by tests: chat_test.go, live_chat_test.go, request_context_test.go, channel_open_test.go, composer_send_test.go, clip_test.go and shell_test.go in app, and cli_test.go:1155/1321/1369.
  - newLiveModelWithClock (shell.go:544) has 0 production and 28 test call sites.
  - newMockModel (mock_source.go:60) has 0 production and 155 test call sites.
  - chatRows (shell.go:1500) is referenced in production only by a comment (1045) and has 20 test call sites.
- Problem: Test scaffolding is compiled into the binary and is part of the package API, and doc.go advertises the "fake chat client" as a package responsibility.
- Recommendation:
  1. Move FakeChatClient to a new package `internal/app/apptest` (or `internal/chatsource/chatsourcetest` after SHELL-004) as `apptest.FakeChatClient`. Update app tests (an external-package import works from in-package tests, as long as apptest does not import app; it needs only the value types, which is why doing this after SHELL-004 is easiest) and cli_test.go.
  2. Move newLiveModelWithClock, newMockModel and chatRows into helpers_test.go (together with SHELL-018's newTestShellModel).
  3. Verify with `go build ./... && go test ./internal/app/ ./internal/cli/` and `go tool staticcheck ./internal/app/` (U1000 must stay clean).
- Target: internal/app/apptest/fake_chat.go (or internal/chatsource/chatsourcetest), internal/app/helpers_test.go
- Depends on: SHELL-004 (for the FakeChatClient move; the other moves can go first)
- Skills: clean-code-guard, golang-testing
- Initial-review ref: new

### SHELL-030 — shell_test.go is a 3168-line test god file mirroring the production god file (new)

- Severity: low
- Category: test
- Effort: M
- Locations: internal/app/shell_test.go:1-3168, internal/app/live_chat_test.go:1-1693
- Evidence: shell_test.go has 3168 lines and 77 top-level `Test*` functions, grouped by prefix: TestLive* (20), TestMock* (18), TestSchedule* (6), TestCommand* (6), TestTheme* (5), and others. live_chat_test.go (1693 lines) tests only the dead LiveChatClient (SHELL-003).
- Problem: Test churn and merge conflicts concentrate in one file, and after SHELL-002 tests no longer sit next to the code they cover.
- Recommendation:
  1. After each SHELL-002 phase-A step, move the tests for the moved functions into a `_test.go` file with the same base name (status_line_test.go, chat_view_test.go, reveal_test.go, ingest_test.go, scroll_test.go, reply_test.go, help_test.go, ...). Pure moves; shared fixtures go into helpers_test.go.
  2. live_chat_test.go is deleted or ported by SHELL-003.
  3. Acceptance: no `_test.go` in internal/app exceeds 800 lines; `go test ./internal/app/ -count=1` runs the same number of tests before and after (compare `go test -list . ./internal/app/ | wc -l`).
- Target: internal/app/*_test.go
- Depends on: SHELL-002, SHELL-003
- Skills: golang-testing, refactoring-guru
- Initial-review ref: new

### SHELL-012 — handleOverlayMouse repeats the same row-to-selection logic three times

- Severity: low
- Category: duplication
- Effort: S
- Locations: internal/app/mouse.go:271-315
- Evidence: Three arms (palette 274-286, emote picker 287-299, channel picker 300-312) each run `overlayRowAtMouse(event, top, H, CH, F)`, then compute `entries` and `index := paletteWindowStart(sel, len(entries), CH-1) + row`, bounds-check, set selected, and execute. Only the field names differ.
- Problem: Copy-paste: a fix to the window math must be applied three times.
- Recommendation:
  1. Extract `func overlayClickIndex(event tea.Mouse, top int, pane paneGeometry, selected, count int) (index int, inside, valid bool)` in mouse.go.
  2. Each arm becomes: compute the index; if `!inside`, return unhandled; if `!valid`, return handled; otherwise set selected and execute.
  3. After SHELL-011, move this into `overlayPanel.handleRowClick`.
  4. Pin with the existing mouse hit tests (`go test ./internal/app/ -run Mouse`).
- Target: internal/app/mouse.go
- Depends on: SHELL-013 (paneGeometry); can be done before it with raw ints
- Skills: code-perfection, refactoring-guru
- Initial-review ref: new

### SHELL-015 — The author-grouping rule is encoded twice (string key and identity struct), kept in sync only by comments

- Severity: low
- Category: duplication
- Effort: S
- Locations: internal/app/shell.go:1606-1633, internal/app/shell.go:1635-1646, internal/app/shell.go:2601-2621
- Evidence:
  - The chatGroupIdentity doc says it is the "allocation-free counterpart of chatAuthorGroupKey: same precedence" (1606-1609), and chatGroupIdentityEqual "mirrors chatAuthorGroupKey equality" (1627).
  - chatAuthorGroupKey (1635) has exactly one caller, continuesActiveGroup (2620): `chatAuthorGroupKey(previous, 0) == chatAuthorGroupKey(message, 1)`.
  - Both scan AuthorLogin, AuthorID, DisplayName, then ID.
  - The key form lowercases with `strings.ToLower`, while the identity form compares with `strings.EqualFold`. These can differ for rare Unicode case-folding pairs.
- Problem: Duplicated knowledge. If the precedence drifts, animating messages draw a duplicate header, the bug continuesActiveGroup exists to prevent. The string version also allocates on every reveal.
- Recommendation:
  1. Pin with a table test: continuesActiveGroup equals `chatGroupIdentityEqual(chatGroupIdentityOf(a), chatGroupIdentityOf(b))` for login, ID-only, display-only, message-ID-only, anonymous and mixed-case pairs.
  2. Change shell.go:2620 to `return chatGroupIdentityEqual(chatGroupIdentityOf(previous), chatGroupIdentityOf(message))`.
  3. Delete chatAuthorGroupKey (it has no test references) and update the two doc comments that mention it.
  4. Move the group functions to chat_grouping.go (SHELL-002 step 19).
- Target: internal/app/chat_grouping.go
- Depends on: none
- Skills: clean-code-guard, code-perfection
- Initial-review ref: new

### SHELL-016 — Misattached doc comments, and "mock" names on the live reveal machinery

- Severity: low
- Category: docs
- Effort: S
- Locations: internal/app/shell.go:845-857, internal/app/shell.go:2233-2238, internal/app/live_chat.go:401-406, internal/app/shell.go:108, internal/app/shell.go:31, internal/app/shell.go:391, internal/app/shell.go:2389-2396, internal/app/shell.go:2509-2516
- Evidence:
  - shell.go:845-854 is the doc paragraph for handleKey (keyboard.go), but it sits directly above droppedMessageCount's doc (855-857).
  - shell.go:2233-2234 ("markMessageDeleted flags every retained message...") precedes applyUserState.
  - live_chat.go:401-403 documents `reconnect` but precedes logReconnectFailure.
  - shell.go:108 claims "incoming, nextIncoming and nextReveal drive the mock chat source only", yet nextRevealID (2389-2396) uses nextReveal for every live message.
  - mockRevealDelay (31) and mockAnimationTickMsg (391) drive the live reveal tick (2509-2516), and nextRevealID falls back to the literal "mock-message" for live messages without an ID (2393).
- Problem: Godoc and readers get wrong information, and the ubiquitous language is broken. "mock" suggests demo-only code and invites deleting live behavior.
- Recommendation:
  1. Move the handleKey paragraph to the handleKey declaration in keyboard.go. Delete shell.go:2233-2234 (channel_state.go already documents markMessageDeleted). Fix or delete live_chat.go:401-403 (the latter if SHELL-003 lands first).
  2. Rename mockRevealDelay -> revealTickInterval, mockAnimationTickMsg -> revealTickMsg, and "mock-message" -> "message". Rewrite the shell.go:108 comment: "incoming and nextIncoming drive the mock source; nextReveal numbers reveal IDs for every source."
  3. These are pure renames. `grep -rn 'mock-message' internal/app` finds no test assertions today. Verify with `go build ./... && go test ./internal/app/`.
- Target: internal/app/shell.go, keyboard.go (later reveal.go)
- Depends on: none
- Skills: clean-code-guard, code-perfection
- Initial-review ref: new

### SHELL-017 — Primitive obsession: animation and avatar modes are stored as strings and compared through string conversions

- Severity: low
- Category: smell
- Effort: S
- Locations: internal/app/shell.go:90-91, internal/app/shell.go:484-489, internal/app/shell.go:517-519, internal/app/shell.go:1168, internal/app/shell.go:1736, internal/app/shell.go:2477, internal/app/shell.go:2561-2572, internal/app/shell.go:2578, internal/app/composer.go:262-266, internal/app/gradient.go:13-17, internal/app/command_palette.go:95, internal/app/command_palette.go:115, internal/app/command_palette.go:135, internal/app/splash.go:158-174, internal/app/animated_text.go:18
- Evidence:
  - The field is `animationMode string`, set from `string(animationConfig.Mode)` (517).
  - It is compared as `m.animationMode == string(animation.ModeOff)` or `string(animation.ModeReduced)` at shell.go:485, 1168, 2477, composer.go:262/266, gradient.go:13/17, command_palette.go:95/135 and splash.go:174.
  - animated_text.go:18 converts it back with `animation.Mode(m.animationMode)`.
  - animationConfigFor(mode string) re-parses it at command_palette.go:115 and shell.go:1736.
  - avatarMode is compared to the literal "off" (2578).
- Problem: A typed value round-trips through strings, so typos compile and the mode is re-parsed on several paths.
- Recommendation:
  1. Change the field to `animationMode animation.Mode`. Keep `animationConfigFor(cfg.Features.AnimationMode)` only at the config boundary (newShellModel, 504-520). Change `splashDeadline` and `splashTaglineStep` to take `animation.Mode`.
  2. Add `func (m shellModel) animationOff() bool` and `animationReduced() bool`, and use them at the call sites above. Replace `animationConfigFor(m.animationMode)` at command_palette.go:115 with a stored `animationConfig animation.Config` on the model, or with `animation.ConfigForMode(m.animationMode)` if that exists (needs-check).
  3. Replace avatarMode with a bool `showAvatars` computed once in newShellModel.
  4. The debug attr (debug.go:28) and the status line (shell.go:967) use `string(m.animationMode)`. Confirm the golden status line is unchanged.
- Target: internal/app/model.go, animation_clock.go, render_options.go
- Depends on: none
- Skills: code-perfection, code-complete
- Initial-review ref: new

### SHELL-023 — ClientOptions duplicates twitchServices field by field; programOptions has an unused parameter

- Severity: low
- Category: duplication
- Effort: S
- Locations: internal/app/shell.go:52-68, internal/app/shell.go:171-194, internal/app/shell.go:548-581, internal/app/shell.go:491-493, internal/app/mock_source.go:51, internal/app/shell.go:452
- Evidence:
  - ClientOptions lists 9 Helix lookups plus SystemNotifier, copied one by one into twitchServices (562-574). The twitchServices doc says "The set mirrors ClientOptions".
  - `func programOptions(w io.Writer, cfg config.Config)` never uses cfg (491-493). It is called at shell.go:474 and mock_source.go:51.
  - RunClientWithOptions mutates its `opts` parameter (452).
  - newLiveModelWithClockAndOptions hardcodes `Detail: "connecting to Twitch IRC"` and `sourceDetail = "live IRC"` (553-560), even for the EventSub transport (cli.go:1388 passes SourceDetail, but the initial Detail stays "IRC").
- Problem: Data clump. Adding a Helix service means editing three places, and unused parameters mislead.
- Recommendation:
  1. Export `type TwitchServices struct{ StreamStatus twitch.StreamLookup; Channels twitch.ChannelManager; Games twitch.GameLookup; Users twitch.UserLookup; Markers twitch.MarkerManager; Clips twitch.ClipManager; Followers twitch.FollowerLookup; Subscriptions twitch.SubscriptionLookup; FollowedChannels twitch.FollowedChannelLookup }`, and put it in ClientOptions as `Services TwitchServices`. shellModel.services becomes `{client ChatSource; notifier SystemNotifier; TwitchServices}`. Update internal/cli/dependencies.go (where opts are filled) to set `opts.Services`.
  2. Drop the cfg parameter from programOptions.
  3. Derive the initial "connecting" detail from `opts.SourceDetail` when it is set.
  4. Compile-only change: `go test ./internal/app/ ./internal/cli/`.
- Target: internal/app/run.go, model.go; internal/cli/dependencies.go
- Depends on: none
- Skills: code-perfection, clean-code-guard
- Initial-review ref: PLAN.md §9 ("typed options rather than a large global Config")

### SHELL-026 — ServiceChatSource construction and teardown smells: one-line literal, magic numbers, a redundant close flag, repeated drain loops

- Severity: low
- Category: smell
- Effort: S
- Locations: internal/app/service_chat.go:42-54, internal/app/service_chat.go:98-174, internal/app/service_chat.go:200-228, internal/app/service_chat.go:152
- Evidence:
  - service_chat.go:44 initializes 9 fields, including five `make(chan ..., 128)`, on one line, while `defaultLiveChatBuffer = 128` exists in live_chat.go:20.
  - `for range events {}` appears 3 times (119-120, 137-138, 162-163).
  - Close sets `c.closed = true` twice (205, 214) and always returns nil.
  - The 3*time.Second recorder deadline is a literal (152).
  - start() is 77 lines and creates three nested context scopes (run, bounded, AfterFuncs).
  - There is no godoc on NewServiceChatSource or on any exported method (55-60, 175, 200, 371).
- Problem: Readability and magic numbers. The startup and teardown ownership rules (who drains, who closes) are implicit, in an area where PLAN §9 asks for documented resource ownership.
- Recommendation:
  1. Add consts `chatSourceBuffer = 128` and `recorderFlushTimeout = 3 * time.Second`. Format the constructor literal one field per line.
  2. Add `func drain[T any](ch <-chan T) { for range ch {} }` and use it at the three sites.
  3. Remove the redundant second `c.closed = true` (214).
  4. Split start into `openService(startup) (events <-chan chatservice.Event, run context.Context, cancel context.CancelFunc, err error)` (the factory plus Run under the bounded context) and `runLoop(run, events, done)` (the goroutine body).
  5. Add a godoc on ServiceChatSource stating channel ownership: only Close closes the output channels, and only after the loop goroutine has exited.
  6. Behavior identical; gate with `go test -race ./internal/app/ -run Service`.
- Target: internal/app/service_chat.go (later internal/chatsource)
- Depends on: none
- Skills: code-perfection, rust-systems-contracts, code-complete
- Initial-review ref: PLAN.md §9 Ports ("Document resource ownership")

## Rejected

- SHELL-024: duplicate of SHELL-005. Same root cause (Fail discovered through an optional assertion); its recommendation is merged into SHELL-005 steps 1, 2 and 5. The LiveChatClient half concerns dead code removed by SHELL-003.
- SHELL-025: mostly refuted. The shell already logs send outcomes (debugSendQueued/Start/Complete, debug.go:41-53) and reconnect lifecycle (app.reconnect.requested/completed/unavailable/already_in_progress, command_palette.go:464-563). The IRC transport logs twitch.irc.send/join/depart/connect.* (twitch/irc/client.go:250-672). The one real gap, rejoin failures being invisible, is covered by SHELL-008 steps 3-4.
