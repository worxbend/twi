# Lane: tests-site

Verified 2026-11-28 against `main` @ b7702a9 (clean tree). This was an adversarial pass over the first reviewer's findings. The source was treated as read-only.

Commands run during verification:
- `go vet ./...`: clean.
- `go tool staticcheck ./...`: clean.
- `go test -coverprofile` for `internal/app` (82.1%), `internal/cli` (61.5%) and `internal/twitch` (43.9%).
- `go test -run TestAutoReconnect -v ./internal/app`.
- `go test ./internal/...` with a throwaway `HOME` and `XDG_STATE_HOME` unset. This exposed TEST-029.
- `go list` to build the import graph.
- A WCAG contrast computation for the site colours.

Not run here: `go test -race ./...` and `govulncheck`. Both are covered by CI (`ci.yml:61`, `:64`).

## Summary

1. **State.** The test suite is large and green: 410 test funcs in `internal/app` and 129 in `internal/cli`. vet and staticcheck are clean. CI runs `-race`, a PTY acceptance script (`ci.yml:94-95`) and CLI smoke checks. The problem is the suite's shape and isolation, not its size.

2. **God test files.**

   | File | Lines | Shape |
   |---|---|---|
   | `internal/app/shell_test.go` | 3168 | 77 Test funcs, not 94 as first reported, plus about 20 helpers/fakes |
   | `internal/cli/cli_test.go` | 2678 | 67 Test funcs |
   | `internal/app/live_chat_test.go` | 1693 | mixes adapter lifecycle and Bubble Tea shell tests |
   | `internal/twitch/irc/irc_client_test.go` | 1258 | |

   Each file is ordered by history, not by bounded context. Feature-named `*_test.go` targets already exist for most of the slices, and they are small (55-235 lines).

3. **Tests are coupled to private layout.** These counts block PLAN A10:
   - `shell_test.go` has 165 `updated.(shellModel)` casts.
   - App tests call `activeChannelState()` 337 times.

   A test harness must land before `shellModel` or `channelState` is split.

4. **Shared fakes and helpers are scattered.** Each lives in an unrelated feature file:
   - `appFakeClock` is in `shell_test.go` and used by 9 files.
   - `appFakeUserLookup` is in `stream_info_test.go`.
   - `visibleChatPage` is in `message_group_test.go`.
   - `newFakeTwitchTransport` is in `live_chat_test.go`.

5. **Test doubles ship in production packages.** None of these has a non-test caller:
   - `app/fake_chat.go` (177 lines)
   - `auth/fake_login.go` (170)
   - `twitch/fake_token_validator.go` (86)
   - `storage/credentials.go:415-560` (`MemoryCredentialStore`, `FailingCredentialStore`)

6. **Global and process-wide seams block parallel tests.**
   - irc has `var newSession` (`client.go:713`), swapped in 14 places. PLAN §9 line 760 bans "Global mutable factories".
   - cli reads `os.Environ()` at 7 sites and `BROWSER` at 1.
   - `cli_test.go` has 79 `t.Setenv` calls and a `TestMain` that calls `os.Setenv`.
   - Only 8 of 129 cli tests call `t.Parallel`, although `tasks/todo.md:3` marks parallel-safe tests as done.

7. **New, verified: tests escape their sandbox.**
   - `internal/twitch/irc` tests create real lease files under `$HOME/.local/state/twi/channel-leases`. The cause is `producer_test.go:78`, which takes the `sendquota.ReserveChannels` default.
   - CI never sets `XDG_STATE_HOME`.
   - The XDG state path resolution is copy-pasted 5 times across `history` and `sendquota` (TEST-029).

8. **Wall-clock waits.**
   - `TestAutoReconnectRestartsAfterTransportEnds` takes 1.85-2.0s on the real 2s backoff (`live_chat.go:25`, `:597`).
   - There is a 300ms negative sleep (`live_chat_test.go:1227`) and several busy-wait polls.
   - This breaks `docs/code-style.md:65`. Go 1.27's `testing/synctest` removes the need for these waits.

9. **Missing safety nets before the restructuring.** All coverage below is per-package.
   - `internal/app` at 0%: `shell.go` `RunClient`, `RunClientWithOptions`, `programOptions`, `Init`, `nextIncomingCommand`, `nextClientModerationCommand`, plus the channel picker view and the LiveChatClient `emit{UserState,Moderation,Membership}`. `service_chat.go handle` is at 45.5%.
   - `internal/cli`: `producer_bootstrap.go` at 0%, `makeDataReader` 0%, `consumeLive` 0%, `runRecord` 7.2%.
   - `automation` and `twitch/jsonbody` have no test files.
   - No test reads `docs/schemas/*.json` or `fixtures.jsonl`.
   - The only golden file is `render/testdata/emoji_rows.golden`.
   - The screenshot generator is skip-only, uses `time.Local`, and its SVGs predate the UI v2 commit.

10. **Published language is scattered (new, TEST-030).** The JSONL DTOs are split across four places:
    - `automation` holds `Record` and `SendResult`.
    - `history` holds `Status` and `PruneResult`.
    - The `diagnostic` DTO is an anonymous struct in `cli/data_options.go:93-98`.
    - The producer input DTO is `cli.producerInput`, unexported.

11. **Architecture enforcement is weak.**
    - Two hand-rolled boundary tests use different algorithms and check direct imports only.
    - There is no layer table and no file-size ratchet.
    - The real import graph already has inward violations that a table must allowlist (TEST-015):
      - `runtimeauth` imports `twitch/helix`.
      - `doctor` imports `render`, `animation` and `theme`.
      - `config` imports `theme`.
      - `animation` imports `render`.

12. **Site** (`site/index.html`, 1009 lines).
    - Inline `<style>` (16-314), inline `<script>` (741-1007) and 15 `style=` attributes make a strict CSP impossible.
    - The copy contradicts itself and the code:
      - The theme count reads 13, Thirteen and 57 in different places.
      - The page says `i` inspects; the keymap has `K` for inspect and `i` for compose.
      - "What's new" stops at v0.14; the current release is 0.19.0.
    - Contrast fails: 2.74:1 on the primary CTA end-stop and 1.74:1 on the light-mode `$` prompt.
    - CSS-only tabs show no focus, there is no skip link, and the nav is hidden on mobile.
    - `pages.yml` grants Pages and OIDC write to the build job, and the site is never validated.

13. **PLAN baseline.**
    - A10 is open; its safety net is missing.
    - A11 is partial: runner DI is done, but env and global coupling remain.
    - A16 is partial: the site and docs drift.
    - A19 is partial: no schema contract tests exist.
    - A21 is done: actions are SHA-pinned.
    - A15 is partial: reconnect contracts exist, but the tests use real time and have no leak checks.

**Order of work for implementers.** Do these first: TEST-004, then TEST-001, TEST-013, TEST-002 and TEST-029. They are pure test-side safety nets and do not change behaviour. Then do the test-file splits: TEST-003, TEST-005, TEST-007, TEST-012. Only then start production splits in other lanes.

## Findings

### TEST-001 — No characterization safety net for the code the restructuring moves first
- **Severity:** high
- **Category:** test
- **Effort:** M
- **Locations:** `internal/app/shell.go:431`, `:437`, `:491`, `:583`, `:2087`, `:2179`, `:2712`, `:2814`; `internal/app/channel_picker.go:217`, `:233`, `:266`; `internal/app/live_chat.go:905`, `:918`, `:930`; `internal/app/service_chat.go:56-60`, `:229`, `:234`, `:371`; `internal/cli/producer_bootstrap.go:23`, `:105`, `:126`, `:155`; `internal/cli/live_data.go:18`, `:62`, `:85`; `internal/cli/consume.go:55`; `internal/cli/record.go:38`; `internal/twitch/messages.go:22`, `:41`, `:148`; `internal/twitch/chat_asset.go:22-65`
- **Evidence:** `go tool cover -func` output from this verification.
  - 0.0%: `RunClient`, `RunClientWithOptions`, `programOptions`, `(shellModel).Init`, `nextIncomingCommand`, `nextClientModerationCommand`, `deleteComposerRune`, `replyContextLine`, `channelPickerView`, `channelPickerLines`, `channelPickerEntryLabel`, `LiveChatClient.emitUserState`, `emitModeration`, `emitMembership`, and `ServiceChatSource.ConnectionStates`, `Moderations`, `UserStates`, `Memberships`, `DroppedMessages`, `captureFailure`, `Identity`.
  - `ServiceChatSource.handle` is at 45.5%.
  - cli: `newProducerDelivery`, `newAcknowledgedSender`, `newAppProducerDelivery`, `makeDataReader`, `isAuthDataError`, `dataErrorCode` and `consumeLive` are at 0%. `runRecord` is 7.2%, `runConsume` 17.2%, `configureStoredRuntimeAuth` 11.1%.
  - `internal/twitch`: `NormalizeIRCOAuthToken`, `IsLoginRune`, `StaticEmoteCDNURL` and all of `chat_asset.go` are at 0% under that package's own tests. needs-check: other packages may exercise them; confirm with `go test -coverpkg=./internal/twitch ./...`.
  - `go test ./internal/automation ./internal/twitch/jsonbody` reports `[no test files]`.
- **Problem:** PLAN A10 and A1 and other lanes will split `shell.go`, `live_chat.go`, `service_chat.go` and `cli.go`. The functions that wire the Bubble Tea loop (Init and the `next*Command` subscriptions), the moderation, userstate and membership bridges, and the cli producer and data bootstrap have no assertions. A move that drops a subscription or wires the wrong adapter passes `go test` and only fails in the PTY script or in live use.
- **Recommendation:**
  1. Create `internal/app/shell_init_test.go`.
     - `TestInitReturnsSubscriptionBatchForLiveSource`: build a live model with `NewFakeChatClient(4)` and the existing `appFakeClock`. Call `Init()`, unwrap `tea.BatchMsg`, run each cmd that is not nil, and assert the set of message types. At minimum this includes a chat message cmd and a connection-state cmd.
     - `TestNextIncomingCommandDeliversFedMessage`: call `FeedMessage`, run `m.nextIncomingCommand()()`, and assert it returns the incoming-message msg with `ok == true`. Use the concrete type name from `shell.go:2087-2110`.
     - Add a test for a closed channel that asserts the not-ok path.
  2. Create `internal/app/live_chat_events_test.go`. Push a membership, a moderation and a userstate event through `fakeTwitchTransport` (`live_chat_test.go:907`). Assert each one arrives on `Memberships()`, `Moderations()` and `UserStates()`. This covers `emit*` at `live_chat.go:905-940`.
  3. Extend `internal/app/service_chat_test.go` with a table test over every `chatservice.Event` kind handled in `service_chat.go:234-340`. Each row asserts the output channel and the payload.
  4. Create `internal/app/channel_picker_test.go`. Add view goldens (using the TEST-013 infrastructure) for an open picker with 0, 1 and 4 follows.
  5. Create `internal/cli/producer_bootstrap_test.go` and `internal/cli/live_data_test.go` (the latter already exists; extend it). Call `newProducerDelivery` and `makeDataReader` with fake factories and assert transport selection. Add a table test for `dataErrorCode` and `isAuthDataError`.
  6. Create `internal/twitch/messages_test.go`. Add table tests for `NormalizeIRCOAuthToken` (with and without the `oauth:` prefix, and whitespace), `IsLoginRune` and `StaticEmoteCDNURL`.
  7. Gate: in the master plan, every production-move task for `shell.go`, `live_chat.go`, `service_chat.go` and `cli.go` depends on this item.
  8. Verify with `go test ./internal/app ./internal/cli ./internal/twitch` and `go tool cover -func` showing the listed functions above 0%.
- **Target:** `internal/app/shell_init_test.go`, `internal/app/live_chat_events_test.go`, `internal/app/channel_picker_test.go`, `internal/cli/producer_bootstrap_test.go`, `internal/twitch/messages_test.go`
- **Depends on:** TEST-004; TEST-013 for step 4
- **Skills:** legacy-seams, code-review-and-quality, planning-and-task-breakdown
- **Initial-review ref:** PLAN.md §10 A10, A19

### TEST-002 — App tests read shellModel/channelState private fields directly; any state split breaks hundreds of assertions
- **Severity:** high
- **Category:** test
- **Effort:** M
- **Locations:** `internal/app/shell_test.go:116-176`, `:346-410`, `:2423-2503`, `:2701-2730`
- **Evidence:**
  - `grep -c 'updated.(shellModel)' internal/app/shell_test.go` returns 165.
  - `grep -o 'activeChannelState()' internal/app/*_test.go | wc -l` returns 337 (first reported as 317).
  - `assertReconnectPreservedChannelState` (`shell_test.go:2701`) reads `model.channels.states[...]` directly.
- **Problem:** Splitting `channelState` into composer, reply, reveal and filter sub-states, or splitting `shellModel` into palette, theme, emote and picker controllers, is the core of A10. Today every such move forces mechanical edits across 300+ assertions in 10+ files. A behaviour-preserving refactor becomes a huge diff in which a broken assertion can hide. The tests pin layout, not behaviour.
- **Recommendation:**
  1. Create `internal/app/harness_test.go` with `type shellHarness struct { t *testing.T; m shellModel }`. Give it these methods:
     - `press(keys ...tea.KeyPressMsg) tea.Cmd`: calls `Update` and does the `shellModel` cast in one place.
     - `send(msg tea.Msg) tea.Cmd`
     - `run(cmd tea.Cmd)`: executes the cmd and feeds the resulting msg back, flattening `tea.BatchMsg`.
     - `view() string`: `ansi.Strip(m.View().Content)`.
     - `resize(w, h int)`
     - Semantic readers: `composer() string`, `reply() *composerReplyContext` (use the actual type from `channel_state.go`), `messages() []twitch.ChatMessage`, `scroll() int`, `focus() shellFocus`, `channel(name string) *channelState`.
  2. Add constructors `newMockHarness(t, channel string, cfg config.Config)` and `newLiveHarness(t, channel string, cfg config.Config, client ChatSource, clock animation.Clock)`. They wrap `newMockModelWithClock` (`mock_source.go:64`) and the live constructor.
  3. Port three representative tests first and keep the assertions identical: `TestMockShellFocusHelpAndComposerInput` (`:116`), `TestLiveShellEnterQueuesComposerSendAndSuccessKeepsComposerCleared` (`:346`) and `TestReconnectPreservesChannelStateAndReportsFailureAndRepeatedRequests` (`:2423`). Run `go test ./internal/app`.
  4. Port file by file during the TEST-003 and TEST-005 splits. New tests must use the harness.
  5. Add a ratchet in `scripts/check-test-coupling.sh`, run in CI next to TEST-016. It counts `updated.(shellModel)` and `.activeChannelState().` outside `harness_test.go` and fails if the count rises above a recorded baseline in `scripts/test-coupling-baseline.txt`.
  6. When `channelState` is later split, only the harness readers change.
- **Target:** `internal/app/harness_test.go`, `scripts/check-test-coupling.sh`
- **Depends on:** TEST-004
- **Skills:** code-perfection, refactoring-guru, legacy-seams
- **Initial-review ref:** PLAN.md §10 A10

### TEST-003 — shell_test.go is a 3168-line god test file spanning 15 features
- **Severity:** high
- **Category:** god-file
- **Effort:** L
- **Locations:** `internal/app/shell_test.go:1-3168`
- **Evidence:** 77 `func Test*` plus about 20 helpers, fakes and types. Verified feature blocks:

  | Lines | Feature |
  |---|---|
  | 54-221 | mock shell basics |
  | 223-344 | inspect |
  | 346-770 and 1005-1170 | composer send and reply |
  | 772-830 and 1563-1623 | sidebar |
  | 831-951 | system notifications |
  | 952-1004 | reply selection |
  | 1173-1525 | reveal animation |
  | 1527-1562 and 2505-2524 | layout bounds |
  | 1625-1809 | theme settings |
  | 1810-1893 | emote picker |
  | 1894-2109 and 2850-2890 | command palette |
  | 2110-2422 | message filters |
  | 2423-2503 | reconnect |
  | 2526-2821 | helpers |
  | 2823-2849 and 3149-3168 | frame tick |
  | 2892-2930 | splash |
  | 2932-2957 | focus cycle and main screen |
  | 2959-2990 | broadcaster lookup |
  | 2992-3052 | emote index |
  | 3054-3147 | stream status |

  Existing feature test files are small: `inspect_test.go` 83, `composer_send_test.go` 55, `command_palette_test.go` 138, `message_filter_test.go` 167, `system_notification_test.go` 194, `splash_chat_test.go` 235 and `status_metrics_test.go` 149 lines.
- **Problem:** The file mirrors `shell.go`'s god-file shape. A reader cannot find the tests for one controller, and production splits cannot move their tests alongside.
- **Recommendation:** Make move-only commits, one or two steps each, and run `go test ./internal/app && go vet ./internal/app` after each.
  1. Do TEST-004 first, so the helpers at 25-52 and 2526-2821 are already gone.
  2. Lines 54-221 and 2932-2957 go to a new `shell_mock_test.go`.
  3. Lines 223-344 append to `inspect_test.go`.
  4. Lines 346-770 and 1005-1170 append to `composer_send_test.go` (about 650 lines afterwards). Lines 952-1004 go to a new `composer_reply_test.go`.
  5. Lines 772-830 and 1563-1623 go to a new `sidebar_test.go`.
  6. Lines 831-951 append to `system_notification_test.go`. `appFakeSystemNotifier` (`:33-50`) moves with them.
  7. Lines 1173-1525 and 2823-2849 and 3149-3168 go to a new `reveal_animation_test.go`, together with the helpers `highThroughputBurstMessages` (2550), `assertHighThroughputFallbackRendering` (2610), `changedRevealFrames` (2660) and `driveRevealToCompletion` (2688).
  8. Lines 1527-1562 and 2505-2524 go to a new `layout_bounds_test.go`.
  9. Lines 1625-1809 go to a new `theme_settings_test.go`.
  10. Lines 1810-1893 go to a new `emote_picker_test.go`. Lines 2992-3052, together with `fakeEmoteListerForApp`, go to a new `emote_index_test.go`.
  11. Lines 1894-2109 and 2850-2890 append to `command_palette_test.go`.
  12. Lines 2110-2422 append to `message_filter_test.go`, together with `filterTestMessages` (2757).
  13. Lines 2423-2503 go to a new `reconnect_test.go`, together with `assertReconnectPreservedChannelState` (2701).
  14. Lines 2892-2930 append to `splash_chat_test.go`.
  15. Lines 2959-2990 go to a new `broadcaster_lookup_test.go`.
  16. Lines 3054-3147 append to `status_metrics_test.go`.
  17. Delete `shell_test.go`. No resulting file may exceed 800 lines; check with `wc -l internal/app/*_test.go | sort -n | tail`.
  18. Lower or remove the `shell_test.go` line in the TEST-016 allowlist.
- **Target:** `internal/app/{shell_mock,composer_reply,sidebar,reveal_animation,layout_bounds,theme_settings,emote_picker,emote_index,reconnect,broadcaster_lookup}_test.go` plus the existing feature test files
- **Depends on:** TEST-004
- **Skills:** refactoring-guru, code-review-and-quality, planning-and-task-breakdown
- **Initial-review ref:** PLAN.md §10 A10

### TEST-007 — cli_test.go is a 2678-line god test file covering 9 commands
- **Severity:** high
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/cli/cli_test.go:1-2678`
- **Evidence:** 67 Test funcs. Verified blocks:

  | Lines | Content |
  |---|---|
  | 27-49 | `TestMain` |
  | 51-70 | help |
  | 71-150 | debug log |
  | 152-379 and 1829-1849 | setup |
  | 380-1081 | login |
  | 1082-1517, 1633-1678 and 2524-2553 | chat |
  | 1518-1632 | refreshed-credential persistence |
  | 1679-1828 | profile |
  | 1850-1977 | config show |
  | 1978-2327 | doctor |
  | 2328-2520 | helpers |
  | 2555-2621 | refresh-capability warning |
  | 2622-2678 | helix factories |

  `cli.go` (1394 lines) still holds chat, config, profile and doctor.
- **Problem:** The test file mirrors `cli.go`'s god-file shape. Each command extracted from `cli.go` (PLAN §9 target tree) would land without its tests next to it.
- **Recommendation:** Make move-only commits; run `go test ./internal/cli` after each.
  1. Create `cli_testsupport_test.go` holding `TestMain` and the helpers 2328-2520: `doctorCheck`, `fakeLoginCallbackWaiter`, `resetLoginTestHooks` (deleted by TEST-009), `freeLocalPort`, `assertOutputDoesNotContain`, `clearTwitchCredentialEnv`, `clearTWIEnv`, `writeStoredCredentialFixture`, `writeRawStoredCredentialFile`, `installValidLiveTokenValidator` (2481) and `saveFailCredentialStore`.
  2. Lines 51-70 go to `root_help_test.go`.
  3. Lines 71-150 go to `debug_log_test.go`.
  4. Lines 152-379 and 1829-1849 go to `setup_test.go`.
  5. Lines 380-1081 go to `login_test.go` (about 700 lines). Optionally split again: `login_callback_test.go` for 988-1081.
  6. Lines 1082-1517, 1633-1678 and 2524-2553 go to `chat_command_test.go`.
  7. Lines 1518-1632 and 2555-2621 go to `credential_status_test.go`.
  8. Lines 1679-1828 go to `profile_test.go`.
  9. Lines 1850-1977 go to `config_command_test.go`.
  10. Lines 1978-2327 go to `doctor_command_test.go`.
  11. Lines 2622-2678 append to the existing `dependencies_test.go`.
  12. Delete `cli_test.go`.
- **Target:** `internal/cli/{cli_testsupport,root_help,debug_log,setup,login,chat_command,credential_status,profile,config_command,doctor_command}_test.go`
- **Depends on:** TEST-009
- **Skills:** refactoring-guru, planning-and-task-breakdown
- **Initial-review ref:** PLAN.md §9 internal/cli target tree

### TEST-013 — No whole-frame TUI goldens; screenshot generator is skip-only, time-zone dependent and stale
- **Severity:** high
- **Category:** test
- **Effort:** M
- **Locations:** `internal/app/screenshot_test.go:28-31`, `:54`, `:76`, `:181-425`; `internal/render/message_test.go:495`; `site/index.html:480`
- **Evidence:**
  - `TestWriteDocsScreenshots` skips unless `TWI_WRITE_SCREENSHOTS=1` (`:29-31`).
  - `screenshotModel` uses `time.Date(2026, 8, 1, 20, 14, 0, 0, time.Local)` (`:76`).
  - The only golden in the repo is `internal/render/testdata/emoji_rows.golden`.
  - git: `docs/assets/screenshots/chat-grouped.svg` was last changed in 76b80d3 (2026-10-06), but `internal/app/shell_view.go` and `internal/render/message.go` were last changed in 4b5368b (2026-10-12, UI v2).
  - The site claims screenshots "cannot drift from what the app prints" (`index.html:480`).
  - `ansiToSVG`, `parseANSILine`, `applySGR` and related helpers make up about 245 lines (`:181-425`).
  - PLAN.md:827 says "retain goldens", and :868 lists "TUI golden/layout tests" as a compatibility surface.
- **Problem:** Splitting `shell_view.go` and the render path is the riskiest UI refactor, and nothing asserts whole-frame output. The existing View tests check substrings. The published screenshots are probably outdated, and regenerating them depends on the developer's time zone.
- **Recommendation:**
  1. In `screenshot_test.go:76`, replace `time.Local` with `time.UTC`.
  2. Create `internal/app/view_golden_test.go` and declare `var updateGoldens = flag.Bool("update", false, "rewrite testdata/views goldens")`. For each `screenshotScenes()` entry, plus these scenes, render `ansi.Strip(model.View().Content)` and compare it to `testdata/views/<name>.txt`:
     - empty channel
     - narrow 48x10
     - channel picker open
     - command palette open
     - inspect open
     - reply mode
     - theme settings

     On mismatch, print a line diff.
  3. Golden files must hold no secrets; the fixtures use mock data only.
  4. The goldens run under plain `go test`, so CI enforces them.
  5. Move `ansiToSVG` and its helpers (`:181-425`) into `internal/app/screenshot_svg_test.go`. This is a pure file split; test files never ship. Keep `TestWriteDocsScreenshots` as a thin generator.
  6. Optional CI step: `TWI_WRITE_SCREENSHOTS=1 TZ=UTC go test -run TestWriteDocsScreenshots ./internal/app && git diff --exit-code docs/assets/screenshots`. This makes the site's claim true. needs-check: confirm the SVG output is byte-stable across runs first.
  7. Land the goldens before any `shell_view.go` or render move. Regenerate the SVGs once now.
- **Target:** `internal/app/view_golden_test.go`, `internal/app/testdata/views/*.txt`, `internal/app/screenshot_svg_test.go`
- **Depends on:** none
- **Skills:** golang-testing, frontend-ui-engineering, legacy-seams
- **Initial-review ref:** PLAN.md §10 A19, §12 line 868, §14

### TEST-015 — Architecture boundaries enforced by two ad-hoc, direct-import-only tests; no layer table
- **Severity:** high
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/twitch/boundary_test.go:25-75`, `internal/chatservice/boundary_test.go:13-38`, `.github/workflows/ci.yml:49-70`
- **Evidence:**
  - `twitch/boundary_test.go` globs `*.go` in its own directory, skips `_test.go` (`:47`), parses with `parser.ImportsOnly` (`:50`) and keeps a forbidden map (`net/http`, …).
  - `chatservice/boundary_test.go` uses `os.ReadDir(".")` and substring matching on "bubbletea", "lipgloss", "/internal/app", "/internal/cli" and "/internal/render" (`:31`).
  - Neither checks transitive imports.
  - There is no golangci config.
  - The real internal import graph (`go list -f '{{.Imports}}'`) contains edges a DDD layering must flag:
    - `runtimeauth` → `twitch/helix` (application → adapter)
    - `doctor` → `render`, `animation`, `theme` (diagnostics → UI), even though `doctor.go:5` says it imports neither Bubble Tea nor lipgloss
    - `config` → `theme`
    - `animation` → `render`
    - `twitch` (domain) → `auth`
  - PLAN §9 names `internal/history/sqlite`, `internal/chat` and `internal/bootstrap`, none of which exist yet.
- **Problem:** The review's main goals (bounded contexts, inward dependency direction, no UI in domain or application code) cannot hold without enforcement. Direct-only checks let `twitch → X → net/http` through. Each new package needs another copied test.
- **Recommendation:**
  1. Create `internal/archtest/layers_test.go` (package `archtest`, test-only, no production code). Get packages via `exec.Command("go", "list", "-deps", "-json", "./...")` with Dir set to the module root (`../..`). This adds no new dependency.
  2. Declare the layer table against the packages that exist today, and update it as packages are created:

     | Layer | Packages |
     |---|---|
     | domain | `internal/twitch`, `internal/automation`, `internal/textsafe`, `internal/emoji`, `internal/sendquota` (pure policy part; needs-check) |
     | application | `internal/chatservice`, `internal/producer`, `internal/runtimeauth`, `internal/history`, `internal/output` |
     | adapter | `internal/twitch/irc`, `internal/twitch/helix`, `internal/twitch/eventsub`, `internal/twitch/jsonbody`, `internal/storage`, `internal/assets`, `internal/auth`, `internal/debuglog` |
     | UI | `internal/app`, `internal/render`, `internal/theme`, `internal/animation` |
     | composition | `internal/cli`, `internal/runtimeapp`, `internal/doctor`, `internal/config`, `cmd/twi` |

  3. Rules, checked on the transitive closure of internal packages and selected third-party modules:
     - Domain imports only the stdlib (forbidding `net`, `net/http`, `os/exec`, `database/sql`) and other domain packages.
     - Application must not import UI, composition, `charm.land/bubbletea/v2` or `charm.land/lipgloss/v2`.
     - Adapters must not import UI or composition.
     - Nothing imports composition except `cmd/twi`.
  4. Add `var knownViolations = map[string]string{"internal/runtimeauth -> internal/twitch/helix": "PLAN A6 shared refresh manager", "internal/doctor -> internal/render": "...", "internal/config -> internal/theme": "PLAN A12", "internal/twitch -> internal/auth": "..."}`. Fail on any new edge. Also fail when an allowlisted edge disappears, with the message "remove it from knownViolations", so the list ratchets.
  5. After the table covers both rules, delete `twitch/boundary_test.go` and `chatservice/boundary_test.go`. Keep their rationale strings as table annotations.
  6. CI enforces the test through the existing `go test ./...` step.
- **Target:** `internal/archtest/layers_test.go`
- **Depends on:** none
- **Skills:** architecture, code-review-and-quality, strategic-ddd
- **Initial-review ref:** PLAN.md §9 Dependency direction

### TEST-004 — Shared app test fakes/helpers live in unrelated feature test files
- **Severity:** medium
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/app/shell_test.go:25-52`, `:2526-2821`, `:2992-3003`; `internal/app/stream_info_test.go:19-80`; `internal/app/channel_metrics_test.go:14-30`; `internal/app/clip_test.go:17`; `internal/app/misc_test.go:18`; `internal/app/message_group_test.go:188`; `internal/app/live_chat_test.go:907-1161`
- **Evidence:** Verified definitions and users:
  - `appFakeClock` (`shell_test.go:25`) is used by `composer_paste`, `render_bench`, `message_drop`, `clear_chat`, `chat_row_cache`, `moderation`, `workload_bench` and `pane_size` tests.
  - `appFakeUserLookup` (`stream_info_test.go:60`) is used by `clip`, `misc` and `shell` tests.
  - `visibleChatPage` (`message_group_test.go:188`) is used by `shell_test`.
  - `newFakeTwitchTransport` (`live_chat_test.go:948`) is used by `live_recording_test` and `service_chat_test`.
  - `lineCount`, `numberedMockMessages`, `mockIncomingMessage` and `messagesContainText` are defined in `shell_test.go` and used by `live_chat`, `pane`, `composer_visual`, `visual_polish`, `message_group` and `mouse` tests.
- **Problem:** These are hidden cross-file dependencies. Splitting `shell_test.go` or `live_chat_test.go` breaks compilation in unrelated tests. Port fakes live in other features' tests, which hides which ports exist.
- **Recommendation:** Move only; no edits.
  1. `internal/app/testsupport_test.go` gets: `appFakeClock` and its methods (25-31, 38-52), `errNetworkUnavailable`, `lineCount`, `numberedMockMessages`, `mockIncomingMessage`, `raidSystemEventMessage`, `messagesContainText`, `lipglossWidth` (deleted later by TEST-017) and `visibleChatPage`.
  2. `internal/app/fakes_ports_test.go` gets one block per port: `appFakeChannelManager`, `appFakeGameLookup`, `appFakeUserLookup` (`stream_info_test.go:19-80`), `appFakeFollowerLookup`, `appFakeSubscriptionLookup` (`channel_metrics_test.go:14-30`), `appFakeClipManager` (`clip_test.go:17`), `appFakeMarkerManager` (`misc_test.go:18`), `fakeEmoteListerForApp` (`shell_test.go:2992-3003`) and `appFakeSystemNotifier` (`shell_test.go:33-37`).
  3. `internal/app/fake_transport_test.go` gets `fakeTwitchTransport`, `blockingConnectTransport` and `fakeRestartTransportFactory` with their types and methods (`live_chat_test.go:907-1161`).
  4. Verify with `go vet ./internal/app && go test ./internal/app`. Do this before TEST-003 and TEST-005.
- **Target:** `internal/app/testsupport_test.go`, `internal/app/fakes_ports_test.go`, `internal/app/fake_transport_test.go`
- **Depends on:** none
- **Skills:** code-perfection, refactoring-guru
- **Initial-review ref:** new

### TEST-005 — live_chat_test.go mixes the transport adapter's lifecycle tests with Bubble Tea shell tests
- **Severity:** medium (downgraded from high: this is a test-only split whose main value comes when the session extraction happens)
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/app/live_chat_test.go:21-452`, `:453-694`, `:695-906`, `:907-1161`, `:1163-1693`
- **Evidence:**

  | Lines | Content |
  |---|---|
  | 21-452 | `LiveChatClient` bridging, redaction, debug logs, send |
  | 453-694 | `RestartableLiveChatClient` reconnect |
  | 695-906 | four `TestLiveShell*` tests driving `shellModel.Update` |
  | 907-1161 | transport fakes |
  | 1163-1239, 1305-1649 | auto-reconnect, Close, generation and runtime channel replay |
  | 1240-1304, 1650-1693 | send results, notice id, emit drop |

  The reconnect tests use unexported hooks: `currentGeneration` (1321), `autoReconnect` (1332), `autoReconnects` (1367) and `isClosed` (1539). PLAN.md:669-670 targets `internal/chat/session.go # lifecycle extracted from app/live_chat.go`.
- **Problem:** Session lifecycle is application or adapter logic, separate from the UI. Its tests sit in the same file as UI state transitions, so extracting `live_chat.go` (PLAN A1 and A15) has no clean test set to move.
- **Recommendation:**
  1. After TEST-004, move 21-452, 1240-1304 and 1650-1693 to `live_chat_client_test.go`.
  2. Move 453-694, 1163-1239 and 1305-1649 to `live_chat_reconnect_test.go`.
  3. Move 695-906 to `shell_channels_test.go`. These are multi-channel routing tests in the UI.
  4. When the session lane moves `LiveChatClient` and `RestartableLiveChatClient` into the PLAN §9 package (`internal/chat`), move `live_chat_client_test.go`, `live_chat_reconnect_test.go` and `fake_transport_test.go` with them. Change only the package clause and keep them in-package, because they use unexported hooks.
  5. Verify with `go test -race ./internal/app`.
- **Target:** `internal/app/live_chat_client_test.go`, `internal/app/live_chat_reconnect_test.go`, `internal/app/shell_channels_test.go`
- **Depends on:** TEST-004
- **Skills:** code-review-and-quality, refactoring-guru
- **Initial-review ref:** PLAN.md §9 (line 669-670), §10 A1, A15

### TEST-029 (new) — irc tests write real lease files into the developer's $HOME; XDG state path resolution copy-pasted 5 times
- **Severity:** medium
- **Category:** test
- **Effort:** S
- **Locations:** `internal/twitch/irc/producer_test.go:78`; `internal/twitch/irc/producer.go:61-75`; `internal/sendquota/leases.go:49-58`; `internal/sendquota/connection.go:17-27`; `internal/sendquota/quota.go:53`, `:233`; `internal/history/store.go:47-57`; `.github/workflows/ci.yml:21-22`
- **Evidence:**
  - I ran `go test ./internal/twitch/irc` with `HOME=<tmp>` and `XDG_STATE_HOME` unset. The run created `<tmp>/.local/state/twi/channel-leases/<sha256>` plus `.lock` files.
  - Cause: `producer_test.go:78` calls `NewProducer` with no `Lease`, `ReserveAuth` or `ReserveJoin`. So `producer.go:71-74` installs `sendquota.ReserveChannels(ctx, config.Login, ...)`, which resolves `os.Getenv("XDG_STATE_HOME")` or `~/.local/state`.
  - CI sets only `XDG_CONFIG_HOME` and `XDG_CACHE_HOME` (`ci.yml:21-22`).
  - The block `base := os.Getenv("XDG_STATE_HOME"); if base == "" { home, err := os.UserHomeDir(); ...; base = filepath.Join(home, ".local", "state") }` is duplicated in `history/store.go:48`, `sendquota/connection.go:18`, `sendquota/leases.go:50`, `sendquota/quota.go:53` and `sendquota/quota.go:233`.
- **Problem:**
  - Tests mutate shared state outside their sandbox.
  - On a developer machine they share the lease directory with a running `twi` and can contend with its channel leases.
  - The same code runs on CI runners' real `$HOME`.
  - The five copies of the path logic will drift: one already returns `(string, error)` and another `(*ChannelLease, error)`.
- **Recommendation:**
  1. Pin first. In `producer_test.go:78`, pass stub `ReserveAuth`, `ReserveJoin` and `Lease` the same way line 41 does. Rerun the temp-HOME check and confirm no `twi` dir appears.
  2. Add `XDG_STATE_HOME: /tmp/twi-state` to `ci.yml` env (next to line 21-22) and to the `mkdir -p` step at line 47.
  3. Extract one resolver. Create `internal/xdgstate` with `func Dir() (string, error)`, which returns `$XDG_STATE_HOME/twi` or `~/.local/state/twi`. Replace the five copies. Callers keep their sub-paths: `history.sqlite3`, `channel-leases`, `connection-quota`, and the quota file names at `quota.go:53` and `:233`.
  4. Add `internal/xdgstate/dir_test.go`, a table test using `t.Setenv` for set, unset and empty values.
  5. Optional guard: add a `TestMain` in `internal/twitch/irc` and `internal/sendquota` that sets `XDG_STATE_HOME` to a temp dir, so future defaults cannot escape.
  6. Verify by repeating the temp-HOME run over `./internal/...` and checking `find "$tmp" -path '*twi*'` is empty.
- **Target:** `internal/twitch/irc/producer_test.go`, `internal/xdgstate/dir.go`, `.github/workflows/ci.yml`
- **Depends on:** none
- **Skills:** golang-testing, legacy-seams, clean-code-guard
- **Initial-review ref:** new (relates to PLAN A11 test isolation)

### TEST-006 — Reconnect/lifecycle tests wait on real time (2s backoff, 300ms negative sleep, busy-waits)
- **Severity:** medium
- **Category:** test
- **Effort:** M
- **Locations:** `internal/app/live_chat_test.go:1163-1239`, `:1227`, `:1536-1546`; `internal/app/live_chat.go:25-26`, `:597`; `internal/twitch/irc/irc_client_test.go:1105-1113`; `internal/chatservice/service_test.go:160`; `internal/app/shell_test.go:2867`, `:2897`, `:2922`, `:3155`
- **Evidence:**
  - `go test -run TestAutoReconnect -v`: `TestAutoReconnectRestartsAfterTransportEnds` took 1.85s and `TestAutoReconnectStopsWhenClientCloses` 0.30s.
  - `live_chat.go:25` sets `initialAutoReconnectDelay = 2 * time.Second`, and `:597` waits with `case <-time.After(chatservice.ReconnectDelay(...))`.
  - `live_chat_test.go:1227` uses `time.Sleep(300 * time.Millisecond)` to prove that nothing happens.
  - Busy-wait polls with `time.Sleep(time.Millisecond)` at `live_chat_test.go:1544` and `irc_client_test.go:1111`.
  - `chatservice/service_test.go:160` sleeps 15ms.
  - `shell_test.go` uses `time.Now()` at 2867, 2897, 2922 and 3155.
  - `docs/code-style.md:65` says: "Do not use wall-clock sleeps when a fake clock or explicit message can drive the behavior."
  - `go.mod:3` is `go 1.27.0`, so `testing/synctest` is available.
  - No test uses synctest today.
- **Problem:** Real-time waits slow the suite and can flake under `-race` on loaded runners. A negative sleep cannot prove absence. These are the Close, reconnect and generation contracts that must survive the session extraction.
- **Recommendation:**
  1. Wrap these tests in `synctest.Test(t, func(t *testing.T) { ... })`: `TestAutoReconnectRestartsAfterTransportEnds`, `TestAutoReconnectStopsWhenClientCloses`, `TestCloseWaitsForAutoReconnectGoroutines` (1359), `TestCloseDoesNotDeadlockAgainstAFailingReconnect` (1462) and `TestReconnectStopsUnbridgedSessionWhenClosedMidflight` (1513). Replace the polling loops with `synctest.Wait()`. The `time.After` at `live_chat.go:597` then advances virtually, with no production change.
  2. Replace the 300ms sleep with `client.Close(); synctest.Wait()` and then assert the built-transport count is unchanged.
  3. Apply the same treatment to `irc_client_test.go:1090-1145` and `chatservice/service_test.go:160`.
  4. needs-check: synctest requires the fakes to block durably, meaning on channels, on `sync.WaitGroup`/`sync.Cond` created inside the bubble, or on time. Blocking on `sync.Mutex` or real network I/O is not durable. Confirm `fakeTwitchTransport` and `fakeIRCSession` are channel-based before converting.
  5. For splash and palette tests, use a fixed `now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)` and pass it through `model.frames.splashUntil` and `FrameMsg{At: now}`.
  6. Verify with `go test -race -count=20 -run 'Reconnect|Close' ./internal/app`. The package time should drop by about 2s.
- **Target:** `internal/app/live_chat_reconnect_test.go` (after TEST-005), `internal/twitch/irc/*_test.go`, `internal/chatservice/service_test.go`
- **Depends on:** none (combine with TEST-005 if convenient)
- **Skills:** golang-testing, golang-concurrency, rust-systems-contracts
- **Initial-review ref:** PLAN.md §10 A15

### TEST-008 — CLI and lower packages read process environment directly, forcing serial, env-mutating tests (A11 only partly done)
- **Severity:** medium
- **Category:** test
- **Effort:** M
- **Locations:** `internal/cli/cli.go:414`, `:745`, `:1017`; `internal/cli/produce.go:245`; `internal/cli/live_data.go:65`; `internal/cli/setup.go:131`; `internal/cli/login.go:164`, `:551`; `internal/config/config.go:168`, `:176`; `internal/storage/credentials.go:130`; `internal/doctor/doctor.go:76`, `:83`; `internal/cli/cli_test.go:27-49`, `:2441-2453`; `internal/cli/dependencies.go:21-45`
- **Evidence:**
  - `config.Load(os.Environ(), ...)` is called at `cli.go:414`, `:745`, `produce.go:245`, `live_data.go:65`, `setup.go:131` and `login.go:164`.
  - `environ := os.Environ()` at `cli.go:1017`; `os.Getenv("BROWSER")` at `login.go:551`.
  - Below cli: `os.UserConfigDir()` at `config.go:168` and `storage/credentials.go:130`, `os.UserCacheDir()` at `config.go:176`, and `os.Environ()` defaults in `doctor.go:76` and `:83`.
  - `cli_test.go` has 79 `t.Setenv` calls. `TestMain` calls `os.Setenv("XDG_CONFIG_HOME"/"XDG_CACHE_HOME"/"TWI_DEBUG_LOG"...)`.
  - 8 of 129 cli tests call `t.Parallel`.
  - `writeStoredCredentialFixture` (`:2441`) uses `storage.NewDefaultCredentialFileStore()`, so it writes wherever the current `XDG_CONFIG_HOME` points.
  - `tasks/todo.md:3` marks "parallel-safe tests" `[x]`.
- **Problem:** `t.Setenv` panics in parallel tests, so command tests stay serial. Credential fixtures depend on call order. Environment and path resolution form a configuration trust boundary that should be injected like the other `runner` dependencies. Injecting only in `cli` is not enough, because `config` and `storage` resolve their own directories.
- **Recommendation:**
  1. Add `environ func() []string` to `runner` (`dependencies.go:21`) and set `r.environ = os.Environ` in `newRunner` (`:45`). Replace the 7 `os.Environ()` call sites with `r.environ()`. Add `func (r *runner) lookupEnv(key string) string` and use it for `BROWSER` (`login.go:551`).
  2. Pass `r.environ()` into `doctor` options explicitly; the `Environ` field already exists at `doctor.go:76`.
  3. Make directory resolution env-driven. Add `config.DefaultPathsFromEnv(environ []string)`, or extend `config.Load` so XDG values come from the passed environ instead of `os.UserConfigDir()`. Give `storage` a constructor that takes the config dir: `storage.NewCredentialFileStoreAt(dir)` next to `NewDefaultCredentialFileStore`. needs-check: list every `NewDefaultCredentialFileStore` caller.
  4. Change `writeStoredCredentialFixture(t, dir string, record)` to write to an explicit dir.
  5. Migrate the tests to `r.environ = func() []string { return []string{"TWI_TWITCH_CLIENT_ID=client-id", "XDG_CONFIG_HOME=" + t.TempDir()} }`, then add `t.Parallel()`.
  6. Remove the env mutation from `TestMain` once no test depends on default paths.
  7. Pin first: `TestConfigShowRedactsSecrets` and `TestDoctorEnvCredentialsTakePrecedenceOverStoredCredentials` must pass unchanged. Then run `go test -race -count=3 ./internal/cli`.
  8. Reopen the `tasks/todo.md:3` item, or annotate it as partial until step 5 is done.
- **Target:** `internal/cli/dependencies.go`, `internal/config/config.go`, `internal/storage/credentials.go`, `internal/cli/*_test.go`
- **Depends on:** TEST-007 (easier after the split); TEST-029 for the state dir
- **Skills:** code-complete, golang-testing, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A11; tasks/todo.md line 3

### TEST-009 — Copy-pasted CLI test scaffolding: run/assert boilerplate, login fixtures, dead hook restoration
- **Severity:** medium
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/cli/cli_test.go:549-634`, `:635-706`, `:1140-1160`, `:2364-2379`, `:2500-2520`
- **Evidence:**
  - `var stdout, stderr bytes.Buffer` appears 55 times.
  - The fake-login setup (QueueBegin, QueueComplete, waiter, browser stub, `MemoryCredentialStore`) repeats across the login tests 549-990.
  - `resetLoginTestHooks` (`:2364-2379`) saves and restores five runner fields, and is called 9 times.
  - There are 45 `old<Field> := r.<field>` saves with deferred restores, for example `:1146-1152`.
  - The file calls `newRunner()` 58 times, and each test owns its runner, so restoring fields on a runner that is discarded is dead ceremony.
  - `saveFailCredentialStore` (`:2500-2520`) duplicates `storage.NewMemoryCredentialStore()` plus `SetErrors(nil, err, nil)` (`credentials.go:443`).
- **Problem:** The noise hides the behaviour under test. The dead save/restore code suggests a shared-state hazard that no longer exists. The duplicated fixtures drift.
- **Recommendation:**
  1. In `cli_testsupport_test.go` add `type cliResult struct { code int; stdout, stderr string }` and `func runCLI(t *testing.T, r *runner, args ...string) cliResult`. Use the actual runner entry method name from `cli.go`.
  2. Add `type loginFixture struct { flow *auth.FakeLoginFlow; store *storage.MemoryCredentialStore; waiter *fakeLoginCallbackWaiter; openedURL *string }` and `func installFakeLogin(t *testing.T, r *runner, opts ...func(*auth.LoginChallenge)) *loginFixture`.
  3. Delete `resetLoginTestHooks` and all `old*`/restore blocks. Confirm first that no package-level runner exists: `grep -n '^var .*runner' internal/cli/*_test.go` currently returns nothing.
  4. Replace `saveFailCredentialStore` with `MemoryCredentialStore.SetErrors`. After TEST-010, use the moved fake.
  5. Do this before TEST-007, so moved tests are already short. Verify with `go test ./internal/cli`.
- **Target:** `internal/cli/cli_testsupport_test.go`
- **Depends on:** none
- **Skills:** clean-code-guard, code-simplification
- **Initial-review ref:** new

### TEST-010 — Test doubles compiled into production packages
- **Severity:** medium
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/app/fake_chat.go:1-177`, `internal/auth/fake_login.go:1-170`, `internal/twitch/fake_token_validator.go:1-86`, `internal/storage/credentials.go:415-560`, `internal/app/doc.go:3-4`, `docs/code-style.md:20-24`
- **Evidence:**
  - A grep of non-test `.go` files finds `FakeChatClient`, `FakeLoginFlow`, `FakeTokenValidator`, `MemoryCredentialStore` and `FailingCredentialStore` referenced only in their defining files.
  - Test users of `FakeChatClient`:

    | File | Uses |
    |---|---|
    | `shell_test` | 23 |
    | `chat_test` | 14 |
    | `channel_open_test` | 6 |
    | `live_chat_test` | 5 |
    | `clip_test` | 3 |
    | `composer_send_test` | 2 |
    | `request_context_test` | 1 |
    | `cli_test` | 6, as a plain `app.ChatSource` (`:1155`, `:1321`, `:1369`, `:1448`, `:1494`, `:1649`) |

  - The other fakes are used in-package by `storage/credentials_test.go` (package `storage`), `twitch/token_validation_test.go` (package `twitch`) and `auth/login_test.go` (package `auth`), and externally by `cli` (`accounts_test`, `cli_test`, `login_device_test`) and `doctor_test`.
  - `app/doc.go:4` lists "fake chat client" as a package responsibility. `docs/code-style.md:24` sanctions "storage test fakes".
  - `app.ChatSource` is 3 methods (`chat.go:12-16`).
- **Problem:** The fakes widen the exported API of domain and adapter packages and ship in the binary. They also make `credentials.go` (912 lines) a god file that mixes persistence with test doubles. Fakes in domain packages blur the domain-vs-test-support boundary that the DDD restructuring is meant to sharpen.
- **Recommendation:** Follow the `net/http/httptest` convention, handling import cycles per package.
  1. **app.** Rename `fake_chat.go` to `fake_chat_test.go`; it stays in package `app` and serves in-package tests. In `internal/cli/cli_testsupport_test.go` add a ~25-line `fakeChatSource` implementing `app.ChatSource` (Messages, ConnectionStates, Close), and use it at the 6 cli call sites. Update `app/doc.go:4`.
  2. **storage.** Create `internal/storage/storagetest/memory.go` with `MemoryCredentialStore` and `FailingCredentialStore`. In-package tests in `storage/credentials_test.go` that use the fakes move to a new `credentials_external_test.go` (package `storage_test`) if they use only exported API. Otherwise keep a small unexported in-package copy. Update the cli and doctor imports and `docs/code-style.md:24`.
  3. **auth.** Create `internal/auth/authtest/fake_login.go`. `auth/login_test.go` either becomes package `auth_test` (needs-check that it uses only exported API) or keeps a test-file copy.
  4. **twitch.** Create `internal/twitch/twitchtest/fake_token_validator.go`. Same treatment for `token_validation_test.go`.
  5. Verify that `go build ./cmd/twi && go tool nm twi | grep -E 'FakeChatClient|FakeLoginFlow|FakeTokenValidator|MemoryCredentialStore'` prints nothing. Then run `go test ./...`.
- **Target:** `internal/app/fake_chat_test.go`, `internal/storage/storagetest`, `internal/auth/authtest`, `internal/twitch/twitchtest`
- **Depends on:** none
- **Skills:** api-and-interface-design, clean-code-guard, rust-linux-apps
- **Initial-review ref:** new

### TEST-011 — irc package uses a package-level mutable session factory swapped by tests
- **Severity:** medium
- **Category:** concurrency
- **Effort:** S
- **Locations:** `internal/twitch/irc/client.go:713-715`, `:186`, `:526`, `:104`, `:158`; `internal/twitch/irc/irc_client_test.go:82`, `:311`, `:590`, `:664`, `:742`, `:904`, `:977`, `:1038`, `:1091`, `:1147`, `:1177`, `:1225`; `internal/twitch/irc/managed_session_test.go:236`; `internal/twitch/irc/connection_quota_test.go:13`
- **Evidence:**
  - `client.go:713` declares `var newSession = func(username, token string, channels []string) chatSession { return newManagedSession(...) }`.
  - It is used inside `NewClient` (`:186`) and on refresh-reconnect (`:526`).
  - It is swapped with save/restore in 14 places (12 in `irc_client_test.go`, 1 in `managed_session_test.go`, 1 in `connection_quota_test.go`).
  - In irc, only `producer_test.go` uses `t.Parallel`.
  - PLAN.md:760 lists "Global mutable factories or service locators" as something to avoid.
- **Problem:** Any parallel test, or a goroutine left running from an earlier test when `newSession` is restored, races on the global. The global also hides a real port (the session factory) that the client should receive by construction.
- **Recommendation:**
  1. Add an unexported field `sessionFactory func(username, token string, channels []string) chatSession` to `Config`. An unexported field in an exported struct can only be set by in-package code and tests.
  2. In `NewClient` (`:158`), resolve `factory := cfg.sessionFactory; if factory == nil { factory = newManagedSession }`. Store it on `Client` (`:104`). Use `c.sessionFactory` at `:186` and `:526`.
  3. Convert the 14 test swaps to `cfg.sessionFactory = func(...) chatSession { return session }`. Delete `var newSession`.
  4. Add `t.Parallel()` to the converted tests. Verify with `go test -race -count=5 ./internal/twitch/irc`.
- **Target:** `internal/twitch/irc/client.go`
- **Depends on:** none
- **Skills:** golang-design-patterns, golang-concurrency, rust-systems-contracts
- **Initial-review ref:** PLAN.md §9 line 760; §10 A11

### TEST-012 — irc_client_test.go (1258 lines) mixes config, OAuth refresh, send framing and lifecycle; fake split across the file
- **Severity:** medium
- **Category:** god-file
- **Effort:** S
- **Locations:** `internal/twitch/irc/irc_client_test.go:411-558`, `:825-842`, `:1072-1089`; `internal/twitch/irc/irc_test.go:14-340`
- **Evidence:**
  - `fakeIRCSession` is declared at 425 with methods at 453-550. Two more methods sit at 1072 and 1078, 500 lines later.
  - `roundTripFunc` and `responseWithStatus` are at 411-424, and `countingReader` at 825.
  - `irc_test.go` holds only normalization and parse tests (`TestNormalizeIRCPrivateMessage:14` … `TestNoticeAuthFailureIsClassifiedByTheTransport:328`). `TestNormalizeChannelTrimsWhitespaceBeforeTheHash` sits at `irc_client_test.go:843`.
- **Problem:** An OAuth refresh change (A6) means scrolling past send-framing and backpressure tests. The fake's methods are split, which makes the double's behaviour hard to audit. `irc_test.go` is misnamed.
- **Recommendation:** Move only; run `go test ./internal/twitch/irc` after each step.
  1. Lines 411-558, 825-842 and 1072-1089 go to `fake_session_test.go`.
  2. Lines 24-147 and 560-588 go to `client_config_test.go`.
  3. Lines 199-410, 589-719, 796-824 and 1208-1258 go to `oauth_refresh_test.go`.
  4. Lines 148-198, 720-795, 1037-1071 and 1146-1207 go to `client_send_test.go`.
  5. Lines 871-1036 and 1090-1145 go to `client_lifecycle_test.go`.
  6. `git mv irc_test.go normalize_test.go` and move 843-870 into it.
  7. Do this after TEST-011, so the moved tests already use the injected factory.
- **Target:** `internal/twitch/irc/{fake_session,client_config,oauth_refresh,client_send,client_lifecycle,normalize}_test.go`
- **Depends on:** TEST-011
- **Skills:** refactoring-guru
- **Initial-review ref:** PLAN.md §10 A6

### TEST-014 — Published JSON schemas and fixtures are not verified by any test; automation package untested
- **Severity:** medium
- **Category:** test
- **Effort:** S
- **Locations:** `docs/schemas/fixtures.jsonl`, `docs/schemas/event-v1.schema.json`, `docs/schemas/send-result-v1.schema.json`, `docs/schemas/diagnostic-v1.schema.json`, `docs/schemas/history-status-v1.schema.json`, `docs/schemas/history-prune-v1.schema.json`, `docs/schemas/producer-input-v1.schema.json`, `internal/automation/records.go:32-61`, `internal/automation/send_result.go:9`, `internal/output/encode_test.go:20-35`
- **Evidence:**
  - Grepping `*_test.go`, `*.py` and `*.sh` for `schemas/`, `fixtures.jsonl` or `event-v1` finds nothing.
  - `go test ./internal/automation` reports `[no test files]`.
  - `fixtures.jsonl` has 2 lines, `type` message and send_result.
  - `event-v1.schema.json` lists 28 `properties`, and `automation.Record` has 28 json-tagged fields.
  - `docs/schemas/README.md:3-6` promises v1 DTOs and strict producer input.
  - `output/encode_test.go` checks only `schema_version` and `cursor` on one record.
- **Problem:** These DTOs are the published language of the automation bounded context. Renaming a field or tag during the planned package moves would silently break external consumers, and the committed schemas would stop matching.
- **Recommendation:**
  1. Create `internal/automation/contract_test.go` (package `automation`).
     - `TestFixturesDecodeStrictly`: read `../../docs/schemas/fixtures.jsonl` and decode each line by `type` into `Record` or `SendResult` with `json.Decoder.DisallowUnknownFields()`. Re-marshal, unmarshal both sides into `map[string]any` and compare key sets. Assert `schema_version == 1`.
     - `TestRecordTagsMatchEventSchema`: load `event-v1.schema.json`, collect the `properties` keys, collect the `Record` json tag names via `reflect` (strip `,omitempty`), and assert set equality both ways.
     - Do the same for `SendResult` against `send-result-v1.schema.json`.
  2. History, diagnostic and producer-input DTOs live outside `automation` (see TEST-030). Until TEST-030 lands, add the equivalent tag-vs-schema tests in their packages:
     - `internal/history/contract_test.go` for `Status` (`coverage.go:30`) and `PruneResult` (`retention.go:19`).
     - `internal/cli/data_contract_test.go` (exists) for `producerInput` (`produce.go:36`) against `producer-input-v1.schema.json`.
  3. Add one fixture line each for `diagnostic`, `history_status` and `history_prune` to `fixtures.jsonl`, and cover them.
  4. Verify with `go test ./internal/automation ./internal/history ./internal/cli`.
- **Target:** `internal/automation/contract_test.go`, `internal/history/contract_test.go`, `docs/schemas/fixtures.jsonl`
- **Depends on:** none
- **Skills:** api-and-interface-design, golang-testing
- **Initial-review ref:** PLAN.md §5-7, §10 A19

### TEST-030 (new) — The automation context's published language is scattered across four packages, including an anonymous struct
- **Severity:** medium
- **Category:** ddd
- **Effort:** S
- **Locations:** `internal/cli/data_options.go:93-98`, `internal/cli/produce.go:36-42`, `internal/history/coverage.go:30-40`, `:65`, `internal/history/retention.go:19-29`, `internal/automation/records.go:32`, `internal/automation/send_result.go:9`, `docs/schemas/README.md`
- **Evidence:**
  - The `diagnostic` record is emitted as `json.NewEncoder(w).Encode(struct{ SchemaVersion int ...; Type string ...; Code string ...; Message string ... }{1, "diagnostic", code, message})` at `data_options.go:93-98`. It has no named type, although `diagnostic-v1.schema.json` is published.
  - The producer input DTO is the unexported `cli.producerInput` (`produce.go:36`).
  - `history.Status` and `history.PruneResult` carry `schema_version`/`type` and are built with literal `Type: "history_status"` and `"history_prune"` (`coverage.go:65`, `retention.go:29`).
  - Only `Record` and `SendResult` live in `internal/automation`.
- **Problem:** In DDD terms the published language has no single home. A consumer-facing schema change requires edits in four packages. The anonymous struct cannot be contract-tested by reflection. The history domain owns wire DTOs, which couples persistence to the external format.
- **Recommendation:**
  1. Add to `internal/automation`:
     - `type Diagnostic struct { SchemaVersion int \`json:"schema_version"\`; Type string \`json:"type"\`; Code string \`json:"code"\`; Message string \`json:"message"\` }`
     - `type ProducerInput struct` (move it from `cli/produce.go:36` and keep the tags)
     - `type HistoryStatus` and `type HistoryPrune`
     - `const ( TypeMessage = "message"; TypeSendResult = "send_result"; TypeDiagnostic = "diagnostic"; TypeHistoryStatus = "history_status"; TypeHistoryPrune = "history_prune" )`
  2. Replace the anonymous struct at `data_options.go:93-98` with `automation.Diagnostic{SchemaVersion: 1, Type: automation.TypeDiagnostic, ...}`.
  3. History keeps its domain `Status`/`PruneResult`, but drops the json tags. The cli or output layer maps them to `automation.HistoryStatus`/`HistoryPrune` at encoding time. Alternative if mapping is too heavy now: keep the types, but take the `Type` constants from `automation`.
  4. Pin first with the TEST-014 contract tests, so the move is proven byte-compatible. Compare `twi record --history-status`-style outputs before and after (needs-check for exact command flags).
- **Target:** `internal/automation/{diagnostic,producer_input,history}.go`
- **Depends on:** TEST-014
- **Skills:** strategic-ddd, api-and-interface-design
- **Initial-review ref:** new (PLAN §5-7 contracts, §9 "internal/output: public DTOs")

### TEST-016 — CI has no file-size / god-file ratchet, so splits can regress silently
- **Severity:** medium
- **Category:** build
- **Effort:** S
- **Locations:** `.github/workflows/ci.yml:49-70`
- **Evidence:** The quality gate runs `check-toolchain`, the action-pin check, `mod tidy`, `fmt`, `vet`, `test`, `-race`, `govulncheck`, `staticcheck` and the builds. There is no size gate. Verified current sizes:

  | File | Lines |
  |---|---|
  | `app/shell.go` | 2912 |
  | `cli/cli.go` | 1394 |
  | `app/live_chat.go` | 1222 |
  | `irc/client.go` | 984 |
  | `storage/credentials.go` | 912 |
  | `render/message.go` | 869 |
  | `app/shell_test.go` | 3168 |
  | `cli/cli_test.go` | 2678 |
  | `app/live_chat_test.go` | 1693 |
  | `irc/irc_client_test.go` | 1258 |
  | `site/index.html` | 1009 |

- **Problem:** Without a ratchet, new features keep growing the god files while the split work is in flight.
- **Recommendation:**
  1. Add `scripts/check-file-size.sh` (`#!/usr/bin/env bash`, `set -euo pipefail`). Iterate over `git ls-files '*.go' 'site/*.html' 'site/*.css' 'site/*.js'`. The limit is 800 lines for non-test files and 1000 for `*_test.go`, unless the file is listed in `scripts/file-size-allowlist.txt` as `<path> <max_lines>`. Fail if a file exceeds its limit, or if an allowlisted file exceeds its recorded max. When an allowlisted file is now under its max, print `lower the allowlist entry`.
  2. Seed the allowlist with the counts above.
  3. Add a CI step after "Check formatting and module files" (`ci.yml:49`): `- name: File size ratchet` / `run: scripts/check-file-size.sh`.
  4. Each split PR lowers or removes its allowlist line.
  5. Validate the script with `shellcheck scripts/check-file-size.sh`.
- **Target:** `scripts/check-file-size.sh`, `scripts/file-size-allowlist.txt`, `.github/workflows/ci.yml`
- **Depends on:** none
- **Skills:** ci-cd-and-automation, github-actions-advanced, bash-pro
- **Initial-review ref:** new

### TEST-019 — No goroutine-leak checks for components that own goroutines
- **Severity:** medium
- **Category:** concurrency
- **Effort:** M
- **Locations:** `internal/app/live_chat.go:578-610`, `internal/app/live_chat_test.go:1359-1391`, `internal/twitch/irc/irc_client_test.go:871-902`
- **Evidence:**
  - A grep for `goleak`, `runtime.NumGoroutine` and `synctest` in `*_test.go` finds nothing.
  - `RestartableLiveChatClient` tracks auto-reconnect goroutines with a WaitGroup (`live_chat_test.go:1367` uses `client.autoReconnects`).
  - The irc client has a connect loop (`TestConnectLoopStopsOnceClosed:871`).
  - CI's `-race` (`ci.yml:61`) finds data races, not leaks.
- **Problem:** The Close contracts (ownership and teardown of goroutines and channels) are what the session and adapter extraction will most likely break. A goroutine left behind after Close passes every current test.
- **Recommendation:**
  1. Use `testing/synctest` for the Close-contract tests, as in TEST-006. When `f` returns, `synctest.Test` waits for every bubbled goroutine; if they are durably blocked forever, it reports a deadlock. So the bubble works as a leak check with no new dependency. A goroutine spinning on timers would not be caught; the reconnect loop is bounded by `maxAutoReconnectAttempts`.
  2. Add one test per owner, each constructing the component with fakes inside `synctest.Test`, calling `Close` and then `synctest.Wait()`:
     - `TestLiveChatClientCloseLeavesNoGoroutines`
     - `TestRestartableClientCloseDuringBackoffLeavesNoGoroutines`
     - `TestIRCClientCloseStopsConnectLoop`
     - `TestChatServiceCloseStopsWorkers`
  3. needs-check: `eventsub` uses `coder/websocket` over real network I/O, which cannot run inside a bubble. Give it a `net.Pipe`-backed fake dialer first, or skip it.
  4. Document the rule in `docs/code-style.md` "Test Style": every goroutine has one owner whose `Close` waits for it.
- **Target:** `internal/app/live_chat_reconnect_test.go`, `internal/twitch/irc/client_lifecycle_test.go`, `internal/chatservice/service_test.go`
- **Depends on:** TEST-006
- **Skills:** golang-concurrency, rust-systems-contracts
- **Initial-review ref:** PLAN.md §10 A15

### TEST-020 — Pages workflow grants deploy permissions to the build job; site is never validated in CI
- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `.github/workflows/pages.yml:14-18`, `:26-44`, `:46-57`; `scripts/build-site.sh:24-28`
- **Evidence:**
  - Workflow-level `permissions: contents: read, pages: write, id-token: write` (`pages.yml:15-18`) applies to both jobs. The comment on line 14 already says only deploy needs id-token.
  - The build job checks out, runs `scripts/build-site.sh`, `configure-pages` and `upload-pages-artifact`.
  - `ci.yml` never touches `site/`.
  - `build-site.sh` copies `site/.` and `docs/assets/.` without checking references.
- **Problem:** Least privilege: the build job, which runs repo scripts, gets an OIDC token and Pages write access it does not need. A broken asset path, invalid markup or content drift (TEST-021) deploys unchecked. Impact is limited because the trigger is push to main or a manual dispatch only.
- **Recommendation:**
  1. Set workflow-level `permissions: contents: read`.
  2. Under `build:` add `permissions: { contents: read, pages: read }`. needs-check: confirm `actions/configure-pages` works with `pages: read`; if not, move "Configure Pages" into the deploy job.
  3. Under `deploy:` add `permissions: { pages: write, id-token: write }`.
  4. Add `scripts/check-site.py`, using only the stdlib `html.parser`. Parse `site/index.html` and check that:
     - every `src`/`href` starting with `assets/` exists under `docs/assets/`
     - every `href="#x"` and `label[for]` target id exists
     - every `<img>` has a non-empty `alt`
     - there is no inline `<script>` or `style=` once TEST-022 lands (optional flag)
  5. Run it in the Pages build job before upload, and in `ci.yml` after the formatting step (`python3 scripts/check-site.py`).
  6. Put the TEST-021 drift checks in the Go test named there, not in this script.
- **Target:** `.github/workflows/pages.yml`, `scripts/check-site.py`, `.github/workflows/ci.yml`
- **Depends on:** none
- **Skills:** github-actions-advanced, security-and-hardening
- **Initial-review ref:** PLAN.md §10 A21 (done) — follow-up

### TEST-021 — Site content contradicts the code (theme count, keybindings, release notes)
- **Severity:** medium
- **Category:** docs
- **Effort:** S
- **Locations:** `site/index.html:7`, `:12`, `:428`, `:553-569`, `:637-650`, `:665-671`; `internal/app/keymap.go:33-70`; `internal/theme/presets.go:11`, `:38`, `:713-720`; `CHANGELOG.md:14`
- **Evidence:**
  - The meta description and og:description say "13 themes" (7, 12).
  - The feature card says "57 built-in themes" (428).
  - The themes section heading says "Thirteen presets" (553) and shows 13 swatches (557-569).
  - `presets.go` has 56 map entries plus `claudePalette`, which makes 57.
  - The key row at 648 says `r / i` = "Reply / inspect message". But `keymap.go:34` maps `i/o` to compose and `:39` maps `K` to inspect.
  - The site omits these bindings that `keymap.go` has: `ctrl+l` (`:66`), `space e/c/x/a/i` (`:43-47`), `alt+1/2/3` (`:52`), `</>` (`:55`), `=` (`:56`), `ctrl+p` (`:64`), `1-4` and `0` (`:50-51`).
  - The last "What's new" card is v0.14 (665). `CHANGELOG.md:14` is 0.19.0.
  - git: `site/index.html` was last changed in 0dc9ec0 (2026-08-08).
- **Problem:** The site teaches a wrong key: `i` opens the composer, not inspect. Swatch hex values and key rows are hand-copied from Go sources with no drift check, so they will keep diverging.
- **Recommendation:**
  1. Fix the copy now:
     - "57 themes" in both metas, the heading at 553 and the section text (pick a representative set of swatches, or link to the picker screenshot).
     - Key rows: `K` = Inspect message, `i` = Write a message, `r` = Reply.
     - Add `ctrl+p`, `ctrl+l`, `space` leader keys, `alt+1/2/3`, `1-4`/`0` and `</>`/`=`.
  2. Add `internal/app/site_drift_test.go` (package `app`; reads `../../site/index.html`).
     - Parse every `<div class="keyrow">` and collect its `<kbd>` texts. Normalize `@ + tab` to `@+tab` and `[ ]` to `[/]`. Assert each one appears in some `keyBindings[i].Keys`. Do not assert the reverse; the site may show a subset.
     - Parse the number word in the themes heading and assert it equals `len(theme.PresetNames())`, or drop the number from the copy.
     - For each `.theme` card whose name matches a preset, assert the swatch hex values equal that preset's palette fields. needs-check: the exact field order in the swatch spans at 557.
  3. Replace the hand-written release cards with a link to `CHANGELOG.md`, or generate them in `build-site.sh` from the top 3 CHANGELOG sections.
  4. Verify with `go test -run SiteDrift ./internal/app`.
- **Target:** `site/index.html`, `internal/app/site_drift_test.go`
- **Depends on:** none (TEST-022 changes the file layout; coordinate the order)
- **Skills:** documentation-and-adrs, frontend-ui-engineering
- **Initial-review ref:** PLAN.md §10 A16

### TEST-022 — Single 1009-line site file with inline CSS/JS and style attributes; no CSP possible
- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `site/index.html:16-314`, `:741-1007`, `:557-569`, `:600`, `:616`; `scripts/build-site.sh:27`
- **Evidence:**
  - `<style>` spans 16-314 (299 lines) and the inline `<script>` spans 741-1007 (267 lines).
  - `grep -c 'style="'` returns 15: the swatches at 557-569 plus margins at 600 and 616.
  - There is no `Content-Security-Policy` meta and no `referrer` meta.
  - GitHub Pages cannot set response headers, so a meta CSP is the only option.
  - `build-site.sh:27` copies `site/.` recursively, so new files ship automatically.
- **Problem:** A strict CSP needs no inline script or style. Today both would need `'unsafe-inline'`, so the page has no defence in depth. A single file mixing tokens, layout, components and behaviour is the front-end equivalent of a god file. frontend-dev-guidelines applies here only in its file-organization rule (separate styles over about 100 lines); the site is plain HTML, not React/MUI.
- **Recommendation:**
  1. Move the CSS to `site/styles.css` and keep the existing comment sections as section headers (tokens, nav, hero, walkthrough `.tw-*`, gallery, screenshot tabs, themes, install, keys, footer). Link it with `<link rel="stylesheet" href="styles.css">`.
  2. Move the IIFE (742-1006) to `site/walkthrough.js` and load it with `<script src="walkthrough.js" defer></script>`.
  3. Replace the 13 swatch `style="background:#..."` attributes with `data-c="#..."` plus a 10-line loop in `walkthrough.js` that sets `el.style.background`. CSSOM writes are allowed under `style-src 'self'`. Or generate one class per theme in `styles.css`. Replace the margins at 600 and 616 with a `.note--spaced` class.
  4. Add `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src 'self'; style-src 'self'; script-src 'self'; base-uri 'none'; form-action 'none'">` and `<meta name="referrer" content="strict-origin-when-cross-origin">`. Note in a comment that `frame-ancestors` is ignored in a meta CSP. needs-check: the page loads no Google Fonts or other external origin (grep for `https://` in `src`/`href` of `link` and `script`).
  5. Verify with `scripts/build-site.sh /tmp/site && python3 -m http.server -d /tmp/site`, then check the devtools console for CSP violations, then run `scripts/check-site.py` (TEST-020).
- **Target:** `site/index.html`, `site/styles.css`, `site/walkthrough.js`
- **Depends on:** none
- **Skills:** security-and-hardening, frontend-ui-engineering, frontend-dev-guidelines
- **Initial-review ref:** new

### TEST-023 — Keyboard accessibility gaps: invisible focus on CSS-only tabs, no skip link, nav removed on mobile
- **Severity:** medium
- **Category:** accessibility
- **Effort:** S
- **Locations:** `site/index.html:249`, `:255-271`, `:484-493`, `:80`, `:321`, `:410`, `:778`
- **Evidence:**
  - `.shots input { position: absolute; opacity: 0; pointer-events: none; }` (249). The radios stay focusable, but no rule shows focus on the labels.
  - The only "focus" selector in the CSS is `.tw-composer.focus` (200); there is no `:focus-visible` anywhere.
  - The radios (484-487) have no fieldset, legend or aria-label.
  - There is no skip link before the sticky `<nav class="nav-links">` (321).
  - `@media (max-width: 760px) { .nav-links a:not(.nav-cta) { display: none; } }` (80) hides every section link on phones and offers no replacement.
  - The Pause button (410) has no `aria-pressed`. The active walkthrough step is shown only through `classList.toggle('on')` (778).
  - `grep -c aria-hidden` returns 0.
- **Problem:** The screenshot tabs fail WCAG 2.2 AA 2.4.7 Focus Visible. The page fails 2.4.1 Bypass Blocks with a sticky nav. Mobile users get no in-page navigation.
- **Recommendation:**
  1. In `styles.css` add `#s1:focus-visible ~ .tabs label[for=s1], #s2:focus-visible ~ .tabs label[for=s2], #s3:focus-visible ~ .tabs label[for=s3], #s4:focus-visible ~ .tabs label[for=s4] { outline: 2px solid var(--brand-soft); outline-offset: 2px; }` and a global `a:focus-visible, button:focus-visible { outline: 2px solid var(--brand-soft); outline-offset: 2px; }`.
  2. Add `role="radiogroup" aria-label="Screenshot"` on the `.shots` container. A fieldset would break the `~` sibling selectors unless the inputs, `.tabs` and `.panelbox` all move inside it, so check that first.
  3. Add `<a class="skip" href="#main">Skip to content</a>` as the first child of `<body>`, and `id="main"` on the first content section. Style it visually hidden until `:focus`.
  4. At 760px and below, replace `display: none` with `.nav-links { overflow-x: auto; white-space: nowrap; }`, or use a `<details>` menu.
  5. In `walkthrough.js`, set `stepEls[k].setAttribute('aria-current', k === i ? 'step' : 'false')` where `.on` is toggled (778), and `toggle.setAttribute('aria-pressed', String(!playing))` in play and pause.
  6. Verify by tabbing through at 320px and 1440px, and with an axe-core run in devtools.
- **Target:** `site/index.html`, `site/styles.css`, `site/walkthrough.js`
- **Depends on:** TEST-022
- **Skills:** frontend-ui-engineering, design:accessibility-review
- **Initial-review ref:** new

### TEST-024 — Text contrast below WCAG AA on the primary CTA, light-mode code prompts and walkthrough timestamps
- **Severity:** medium
- **Category:** accessibility
- **Effort:** S
- **Locations:** `site/index.html:114`, `:25-28`, `:34-46`, `:102-105`, `:291`, `:149`, `:177`, `:179`
- **Evidence:** Ratios computed in this verification with the WCAG relative-luminance formula:

  | Element | Colours | Ratio | Notes |
  |---|---|---|---|
  | `.btn-primary` end-stop | `#fff` over `--accent` `#f97362` | 2.74:1 | gradient `linear-gradient(135deg, var(--brand), var(--accent))` (114); the start `#9146ff` is 4.64:1, and light mode's `#7b2fff` start is 5.69:1; text is .97rem/600, so 4.5:1 is required |
  | `.code .p` (light mode) | `--green` `#4ade80` on `--bg-soft` `#ffffff` | 1.74:1 | the light block (34-46) does not override `--green` |
  | `h1 .grad` end (light mode) | `#f97362` on `--bg` `#f7f5fb` | 2.53:1 | below the 3:1 large-text minimum |
  | `.tw-row .t` timestamps (179) | `--tw-dim` `#7b829c` on the row background `--tw-surface` `#2b2d3c` (177) | 3.57:1 | |

- **Problem:** The main call to action fails WCAG 1.4.3, and so do the install prompts in light mode.
- **Recommendation:**
  1. `.btn-primary`: either use a solid `background: var(--brand)` (4.64:1 dark, 5.69:1 light), or end the gradient on a darker accent such as `#c2410c` (5.18:1 against white). needs-check the second option with whoever owns the visual design.
  2. In the light-mode `:root` block (34-46), add `--green: #15803d` (5.02:1 on white) and `--accent: #c2410c`.
  3. Raise `--tw-dim` to `#959cb5` (4.99:1 on `#2b2d3c`). The first report's `#8a91ab` is only 4.35:1 and does not pass.
  4. Recompute both colour schemes and record the ratios in a CSS comment next to the tokens.
- **Target:** `site/styles.css` (or `site/index.html` `:root` before TEST-022)
- **Depends on:** none
- **Skills:** frontend-ui-engineering, frontend-design
- **Initial-review ref:** new

### TEST-017 — Terminal-bounds assertion copy-pasted across app tests
- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/app/shell_test.go:1326`, `:1491`, `:1547`, `:1595`, `:2415`, `:2518`, `:2819-2821`; `internal/app/activity_layout_test.go:27`; `internal/app/composer_visual_test.go:131`; `internal/app/visual_polish_test.go:78`, `:96`
- **Evidence:**
  - Ten "fits within width" loops of the form `for i, line := range strings.Split(...) { if got := lipglossWidth(line); got > w { t.Fatalf(...) } }` sit at the locations above.
  - Another ~13 places assert exact width (`got != width`) in `components_test`, `pane_test`, `tabs_test`, `message_group_test`, `pane_size_test`, `composer_visual_test:25` and `visual_polish_test:17`. That is a different invariant; the first report counted both kinds as 24 copies.
  - `lipglossWidth` (`shell_test.go:2819`) is a pass-through over `lipgloss.Width`.
- **Problem:** "Every frame fits the window" is the core TUI layout contract. It is re-implemented with small differences: some copies check height and some do not. A fix will not reach every copy.
- **Recommendation:**
  1. In `testsupport_test.go` add `func assertViewFits(t *testing.T, view string, width, height int)`. It calls `t.Helper()`, checks `lineCount(view) == height` when `height > 0`, and checks that each line's `lipgloss.Width` is at most `width`, printing the full view on failure.
  2. Add `func assertLinesExactWidth(t *testing.T, view string, width int)` for the exact-width cases.
  3. Replace the 10 "fits" loops. Replace the exact-width loops where the shape matches.
  4. Delete `lipglossWidth`.
  5. Expose the helper through the harness as `h.assertFits()` (TEST-002).
- **Target:** `internal/app/testsupport_test.go`
- **Depends on:** TEST-004
- **Skills:** code-simplification, clean-code-guard
- **Initial-review ref:** new

### TEST-018 — Multi-scenario mega-tests hide which behaviour failed
- **Severity:** low
- **Category:** test
- **Effort:** S
- **Locations:** `internal/app/shell_test.go:613-771`, `:2005-2109`; `internal/twitch/irc/irc_client_test.go:310-410`
- **Evidence:**
  - `TestLiveShellKeepsComposerSendStatePerChannel` (613-771, 159 lines) covers six scenarios in sequence.
  - `TestCommandPaletteAndKeyboardShortcutsClearAndReconnect` (2005-2109, 105 lines) covers five.
  - `TestIRCClientAuthRefreshPersistenceFailureWarnsAndReconnectsWithRefreshedToken` (310-410) is 101 lines.
  - All three use `t.Fatalf`, so the first failure hides every later scenario.
- **Problem:** The test names do not identify the broken behaviour, and these are the hardest tests to move during the splits.
- **Recommendation:**
  1. Split each into `t.Run` subtests over a shared fixture, for example `perChannelSendFixture(t) (*shellHarness, *FakeChatClient)` with subtests "beta action succeeds off-channel", "alpha reply rate-limited keeps draft and reply", "beta failure restores only beta draft" and "sends are ordered".
  2. Split the palette test into `TestPaletteClearLocalKeepsDraft`, `TestCtrlLRequiresConfirm`, `TestPaletteReconnect`, `TestCtrlRReconnectPreservesDraft` and `TestReconnectUnavailableInMock`.
  3. Keep the assertions identical.
- **Target:** `internal/app/composer_send_test.go`, `internal/app/command_palette_test.go`, `internal/twitch/irc/oauth_refresh_test.go`
- **Depends on:** TEST-002, TEST-003
- **Skills:** code-perfection
- **Initial-review ref:** new

### TEST-025 — Site semantics and motion: emoji announced as content, code not in pre/code, reduced motion partly honoured, wrong comment
- **Severity:** low
- **Category:** accessibility
- **Effort:** S
- **Locations:** `site/index.html:339`, `:346-348`, `:427`, `:489-492`, `:585-616`, `:286-291`, `:48`, `:115`, `:242`, `:233-237`, `:984-995`
- **Evidence:**
  - Decorative emoji sit inside text with no `aria-hidden` (`grep -c aria-hidden` returns 0): "⚡ Terminal-native…" (339), "🚀 Get started", "⭐ Star on GitHub", "📖 Quickstart" (346-348), the `.ico` spans on the cards, and the tab labels (489-492).
  - The install commands are `<div class="code">` with `white-space: pre` (286-290, 585+).
  - `html { scroll-behavior: smooth; }` (48) and the hover `translateY` on `.btn` (115), `.card`, `.gallery figure` (242) and `.theme` are not disabled in the reduced-motion block (233-237).
  - The comment at 990 says "show the finished state", but the code above it (`reset(); step(0);`, 986-987) shows the starting state.
- **Problem:** Screen-reader output is noisy, code is not exposed as code, and the reduced-motion preference is only partly honoured. The comment is wrong.
- **Recommendation:**
  1. Wrap each decorative emoji as `<span aria-hidden="true">🚀</span>`.
  2. Convert the `.code` divs to `<pre class="code"><code>…</code></pre>`, and adjust the CSS margin reset for `pre`.
  3. In `@media (prefers-reduced-motion: reduce)` add `html { scroll-behavior: auto; } .btn, .card, .gallery figure, .theme { transition: none; } .btn:hover, .card:hover, .gallery figure:hover, .theme:hover { transform: none; }`.
  4. Change the comment at 990 to "show the starting state", or render the final frame under reduced motion.
- **Target:** `site/index.html`, `site/styles.css`, `site/walkthrough.js`
- **Depends on:** TEST-022
- **Skills:** frontend-ui-engineering
- **Initial-review ref:** new

### TEST-026 — Site performance and sharing metadata: no image dimensions, eager hidden-tab SVGs, relative SVG og:image
- **Severity:** low
- **Category:** performance
- **Effort:** S
- **Locations:** `site/index.html:13`, `:352`, `:496-508`, `:526-542`
- **Evidence:**
  - None of the `<img>` tags has `width` or `height`.
  - The four tab SVGs (496-508) are 72, 72, 68 and 68 KB (`du -k`). The tab-1 SVG duplicates the hero (352), but tabs 2-4 (about 208 KB) load eagerly although they are `display:none`.
  - The gallery PNGs are already `loading="lazy"` (526-542).
  - `og:image` is the relative `assets/twi-banner.svg` (13). Social scrapers need an absolute URL and generally do not render SVG.
  - There is no `og:url` and no `<link rel="canonical">`.
- **Problem:** Avoidable layout shift, about 200 KB of extra first-load bytes, and broken social previews.
- **Recommendation:**
  1. Add `width` and `height` to every `<img>`, matching the SVG `viewBox` and the PNG pixel sizes. Read them with `head -c 400 file.svg` and `file *.png`.
  2. Add `loading="lazy"` to tab figures 2-4.
  3. Add a 1200x630 PNG card at `docs/assets/twi-card.png`. Set `og:image` to the absolute Pages URL, and add `og:url` and `<link rel="canonical">` with the same base.
- **Target:** `site/index.html`, `docs/assets/twi-card.png`
- **Depends on:** none
- **Skills:** performance-optimization, frontend-ui-engineering
- **Initial-review ref:** new

### TEST-028 — Walkthrough script smells: state stored in button text, dead loop, magic timestamp strings
- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:** `site/index.html:1001`, `:868-872`, `:805`, `:892`, `:757-767`, `:742-744`
- **Evidence:**
  - Resume-on-visible reads `toggle.textContent === 'Pause'` (1001), so the UI label is the state.
  - `for (var i = 1; i <= 1; i++)` (868) runs exactly once.
  - Timestamps are built as `'13:0' + (rows.children.length % 9)` (805) and `'13:0' + (s + 3)` (892). The script array has 4 entries (884-889), so the output is correct today. Adding entries until `s + 3 >= 10` would print `13:010`, and the first form wraps at 9.
  - The visibility pause (1002) does not update the note text.
  - Cancellation works: stale `setTimeout` callbacks throw `STOP` through `guard`.
- **Problem:** Copy and logic are coupled, so renaming the button breaks auto-resume. Dead code and magic strings make the script harder to keep in step with the real keymap, which its comment claims it mirrors (742-744).
- **Recommendation:**
  1. Add `var userPaused = false;`. Set it in the toggle click handler and test `!userPaused` at 1001 instead of the button text.
  2. Replace the loop at 868-872 with its body run once (`i = 1`).
  3. Add `function clock(minute) { return '13:' + String(minute).padStart(2, '0'); }` and use it at 805 and 892.
  4. On visibility pause, set `note.textContent = 'Paused while off-screen.'`.
- **Target:** `site/walkthrough.js`
- **Depends on:** TEST-022
- **Skills:** clean-code-guard, javascript-pro
- **Initial-review ref:** new

## Rejected

- TEST-027 — Rejected as pure visual taste with no maintenance or correctness cost. The criticism is of gradient blobs, kickers, emoji cards and the brand palette versus the TUI palette. Revisit it as a separate frontend-design task if the owner wants a redesign; the actionable accessibility parts are covered by TEST-023, TEST-024 and TEST-025.
- Partial claim inside TEST-017 — "24 copies" was wrong. It mixed exact-width assertions with fits-within checks; the count is corrected in the finding.
- Partial claim inside TEST-024 — `--tw-dim: #8a91ab` gives 4.35:1, which fails 4.5:1. Replaced with `#959cb5`.
- Partial claim inside TEST-013 — the proposed `internal/devtools/termsvg` package is unnecessary, because test files never ship. Replaced with a test-file split.
- Partial claim inside TEST-003 — "94 Test funcs" was wrong; the count is 77.
- Partial claim inside TEST-002 — the `activeChannelState()` count is 337, not 317.
- Partial claim inside TEST-011 — the swap count is 14, not "12+" or 13. PLAN's ban is at §9 line 760 ("Global mutable factories"), not under "Operational principles".
