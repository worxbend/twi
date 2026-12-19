# ADR 0012: terminal text sanitisation at ingest

Status: accepted 2026-11-28. Refines the "normalize before rendering" rule of
[ADR 0004](0004-normalize-chat-events-before-rendering.md), which states no
sanitisation rule of its own.

Task ids (`T-nnn`) and finding ids (`NET-nnn`, `SEC-nnn`) refer to the
restructuring plan from the 2026-11-28 architecture review
(`docs/review/00-master-plan.md`). This ADR records the decision that T-029
implements (NET-001, SEC-014, SEC-013).

## Context

twi shows text it did not write. A terminal acts on control bytes inside that
text: an ESC starts an escape sequence, a C1 CSI (0x9b) does the same in
terminals that honour 8-bit controls, and a bidi override (U+202E) makes one
string display as another. `internal/textsafe.Display` removes those
characters. At commit `c3e372c` it was applied in three different places:

- The IRC adapter (`twitch/irc/normalize.go`) and the Helix adapter
  (`twitch/helix/*.go`) applied it at ingest, to every display field.
- The EventSub adapter (`twitch/eventsub`) applied it nowhere. Chatter names,
  message text, reply bodies, system messages, fragment text, badge info,
  moderation reasons and moderation parameters were copied verbatim into
  `twitch.Event`.
- The render funnel (`render/fragment.go`, `fragmentFallbackText`) applied it
  again to every drawn fragment.

The `textsafe` package doc said the opposite of the code: wire text was "kept
intact wherever twi stores or forwards it, and cleaned on the way to the
terminal". So a `twitch.ChatMessage` meant different things depending on the
adapter that built it. History stored sanitised IRC text and raw EventSub
text for the same message. Consumers that never pass through the render
funnel (activity strings built from `DisplayName`, roster and mention
autocomplete, width math done before drawing, `output` encoders) were safe
only if their transport happened to be IRC.

`textsafe` itself had two gaps (SEC-013):

- It ranged over the string, so a lone invalid byte such as `0x9b` decoded as
  U+FFFD, which is not a control. `NeedsSanitizing` returned false and
  `Display` returned the raw C1 byte unchanged. When another unsafe rune was
  present, the slow path re-encoded the same byte as U+FFFD instead, so the
  two paths disagreed.
- Its bidi list omitted U+061C ARABIC LETTER MARK.

## Decision

### Normalized text is display-safe

Every display field of a `twitch.Event` that an adapter produces has already
passed through `textsafe.Display`. Display fields are author and target
names and logins, message text, system text, reply parent login, author and
text, fragment text, badge set, version and info (set and version since the
2026-12-18 amendment), moderation reasons, and the values of curated
parameter maps (`UserNotice.Params` and `ModerationEvent.Parameters` from
EventSub).

Each adapter owns this at its single exit point:

- IRC: the `Normalize*` functions in `twitch/irc/normalize.go`.
- EventSub: `twitch/eventsub/sanitize.go`, called at the end of `normalize`
  (chat messages), of `normalizeControl` for `channel.chat.notification`, and
  of `normalizeModeration`. It runs after `/me` detection, because the CTCP
  delimiter (0x01) that marks an action is itself a control and would
  otherwise be removed first.
- Helix: at decode, as today.

Application, history, output and UI code may rely on it. They must not add
their own sanitisation for adapter-produced text; the adapter is the
boundary.

Untrusted Twitch JSON (Helix, EventSub and the OAuth endpoints) stays on the
`encoding/json` v1 API, which decodes leniently (case-insensitive member
names, the last of repeated names, invalid UTF-8 as U+FFFD) before the
adapter sanitises the result, because `encoding/json/v2` rejects repeated
names and invalid UTF-8 by default, and a Twitch payload twi does not control
would then become a dropped message or a failed request where sanitising
already makes it safe.

### The render strip stays as defence in depth

`render.fragmentFallbackText` keeps calling `textsafe.Display`. It also covers
text that never came from an adapter (mock data, history written by older
versions, locally built strings), and it costs nothing on clean text because
`Display` returns its input unchanged when there is nothing to remove.

### Diagnostic maps stay verbatim

`RawTags` on every event and the IRC `UserNotice.Params` map are the
protocol's own key/value pairs, kept so the inspect panel can show a message
as Twitch sent it. They are exempt from the ingest rule. Code that shows them
sanitises them itself (`widget.RedactDiagnosticText` and
`widget.InspectRawTagsLine` in `internal/app/widget`). EventSub has no raw
tag map; its parameter maps hold curated values and are sanitised.

### Identifiers are not display fields

Message, user and room ids, channel logins taken from Twitch routing fields
(`Channel`, `SourceChannelLogin`), colours and type tags are not covered. A
badge's set and version are display fields, not identifiers (amendment
below).
Neither adapter sanitises them today. The render strip still applies when
they are drawn. Widening the rule to them is a separate decision.

### What textsafe removes

`Display` drops, rather than replaces:

- C0 controls, DEL and C1 controls (`unicode.IsControl`);
- every byte that is not part of a valid UTF-8 sequence. A lone `0x9b` is
  an 8-bit CSI to a terminal that honours C1; dropping invalid bytes also
  makes the result valid UTF-8. A well-formed U+FFFD in the input is kept;
- the bidi formatting characters LRM, RLM, ALM (U+061C), the embeddings and
  overrides U+202A..U+202E, and the isolates U+2066..U+2069;
- LINE SEPARATOR (U+2028) and PARAGRAPH SEPARATOR (U+2029). Unicode line
  breaking (UAX #14) classes both as mandatory breaks (BK), so wrapping code
  that follows it would start a new row in the middle of one message. A chat
  row is a single logical line, and no chat text needs them.

Zero-width joiners, non-joiners and variation selectors stay, because emoji
are built from them. `NeedsSanitizing` reports exactly the condition under
which `Display` changes its input, and clean text costs no allocation.

### Parity is a test

`internal/twitch/adaptertest.AssertDisplaySafe` walks every string reachable
from a `twitch.Event` by reflection and fails on any that
`textsafe.NeedsSanitizing` flags, except named exempt paths. The IRC and
EventSub escape tests feed the same hostile payload through every display
field and call it. A new field is covered without anyone remembering to add
it. `adaptertest` is test support: production code must not import it
(`internal/archtest`), and it may import only `twitch` and `textsafe`.

## Alternatives considered

- **Sanitise only at the sinks (the old package doc).** Rejected: IRC and
  Helix already sanitise at ingest, every sink would have to remember to do
  it, and history would keep storing the same message two ways.
- **Sanitise in `internal/app` or `internal/output`.** Rejected: it moves the
  boundary away from the untrusted input and still leaves history and other
  consumers inconsistent.
- **Replace removed characters with a visible glyph.** Rejected: a stray
  control byte in an ordinary message would put noise on screen, and there is
  nothing useful to show in its place.
- **Keep U+2028/U+2029.** Rejected: they carry no meaning in a single chat
  line, and keeping them depends on every wrapper ignoring UAX #14.

## Consequences

- EventSub chat text, names, reasons and parameters now match what IRC
  produces for the same hostile input. Records captured before this change
  may still hold raw EventSub text; the render strip covers them on display.
- Text containing invalid UTF-8, ALM or line and paragraph separators loses
  those characters everywhere `Display` runs.
- A new adapter or a new display field must sanitise at the adapter exit
  point and extend the adapter's escape test. `AssertDisplaySafe` fails if a
  new string field is left raw.
- `internal/archtest` has a row for `internal/twitch/adaptertest`.

## Amendment 2026-12-18

**Badge set and version are display fields.** A text badge label shows both
(`[subscriber/12]`, `render.badgeName`). The IRC adapter already passed the
set, the version and the info of every badge through `textsafe.Display`; the
EventSub adapter passed only the info, so a hostile `set_id` or `id` reached
the terminal raw on EventSub alone. `eventsub.sanitizeBadges` now cleans all
three. The escape tests of both adapters put `adaptertest.HostileBadgeSet`
and `adaptertest.HostileBadgeVersion` in a badge and require the normalized
badge to equal `adaptertest.SafeHostileBadge()`, so the two transports
produce the same badge for the same hostile input.

**`RawEvent` keeps only its display-safe text and its tag map.**
`twitch.RawEvent.Raw`, the whole IRC line kept unsanitised, and
`RawEvent.RawType`, its command, are removed. Nothing outside the IRC
adapter read an event's `Raw` payload, and the automation record
(`fromtwitch.Record`) has no raw kind. `RawEvent.Text` stays display-safe and
`RawEvent.RawTags` stays an exempt diagnostic map, as above. The `EventRaw`
events themselves stay: `chatservice` reports its drop and malformed counts
on every upstream event, and the IRC client stamps its last-event time from
them, so removing them would change when both happen.

## Amendment 2026-12-18: the identifier exemptions are a list

**The identifier paths are named once.** `adaptertest.IdentifierPaths` lists
the `twitch.Event` field paths, as `AssertDisplaySafe` names them, that
"Identifiers are not display fields" exempts:

- message, user, room, delivery, emote and emote-set ids, with the emote,
  badge and fragment `Ref` asset references built from them;
- channel logins taken from Twitch routing fields (`Channel`,
  `SourceChannelLogin`);
- author colours;
- type tags (`Type`, `PlatformMessageType`, fragment `Type`).

A field missing from the list is a display field and must be sanitised.
Adding a path widens the exemption and needs this ADR's rule for it; removing
one, once an adapter sanitises the field, narrows it. The list does not
change the decision above: neither adapter sanitises these fields yet, and
the render strip still applies when they are drawn.

**Fuzz targets hold both adapters to the rule.**
`FuzzWireLineIsDisplaySafe` (`internal/twitch/irc`) parses an arbitrary IRC
wire line with `parseWireLine`, normalizes it, and calls `AssertDisplaySafe`
with `IdentifierPaths` and the IRC raw maps (`RawTags`, `UserNotice.Params`)
as exempt paths; its seeds include malformed lines that used to panic the
IRC parser. `FuzzNormalizeIsDisplaySafe` (`internal/twitch/eventsub`) does the
same for an arbitrary subscription type and event payload. The escape tests
stay: they fill every display field with `adaptertest.Hostile`, which random
input rarely reaches.

## Amendment 2026-12-19: write-only clipboard copy (OSC 52)

**Security pass signed off for write-only clipboard copy.** The backlog
deferred clipboard copy until a security pass checked what reaches the
terminal. This amendment signs off write-only copying of a selected message's
fields through Bubble Tea's `tea.SetClipboard` (OSC 52, base64-encoded),
subject to four rules:

- **What is sent:** only user-initiated copies of a selected message's body
  text (`y`), author login (`Y`), or first `http`/`https` URL found in the
  body text (`u`), triggered from chat/inspect or the command palette. Deleted
  messages refuse text and link copies; `RawTags`, diagnostic maps, and emote
  or badge CDN `AssetRef.URL` values are never copied.
- **Sanitisation and secret redaction:** every clipboard payload passes
  through `textsafe.Display` first and `internal/secret.Redactor` second
  (`widget.CopyPayload` / `widget.RedactDiagnosticText`) before reaching
  `tea.SetClipboard`. Running `textsafe.Display` first strips C0/C1 controls,
  DEL, invalid UTF-8 bytes, bidi overrides/isolates, and U+2028/U+2029 so
  attacker bytes cannot split a credential token to evade redaction, inject
  terminal escape sequences, or smuggle spoofed text into another
  application — covering mock, history, and older stored records in addition
  to live adapters. Bubble Tea then base64-encodes the cleaned UTF-8 bytes
  inside OSC 52 (`\x1b]52;c;<base64>\x07`).
- **Write-only (no clipboard reads):** `twi` must never request a clipboard
  read (`tea.ReadClipboard`, `tea.ReadPrimaryClipboard`, or OSC 52 `?`
  queries). `TestNoClipboardReadRequestsInProductionCode` holds `cmd/` and
  `internal/` to this rule.
- **OSC 52 support caveats:** OSC 52 is best-effort and handled by the
  terminal emulator, with no external clipboard binary (`xclip`, `wl-copy`,
  `pbcopy`) invoked. Terminals that disable or ignore OSC 52 silently drop
  the write, and `tmux` requires `set -g set-clipboard on` (and outer
  passthrough when nested) to forward it to the system clipboard. `twi`
  shows a short status notice confirming the copy request was sent rather
  than claiming OS clipboard delivery. Bulk or file export remains outside
  this sign-off.

## Amendment 2026-12-19: clickable links (OSC 8)

**OSC 8 hyperlinks follow strict scheme, framing, and sanitisation rules.**
`internal/render` wraps matched `http://` and `https://` URLs in OSC 8
hyperlinks (`ESC ]8;;URL ST ... ESC ]8;; ST`, using `ESC \` as ST) when
hyperlinks are enabled (default on; disabled via `hyperlinks = false` or
`TWI_HYPERLINKS=false`), subject to four rules:

- **Strict scheme allow-list:** URL detection uses
  `mvdan.cc/xurls/v2`'s `StrictMatchingScheme` anchored to `http://` and
  `https://`, rejecting matches embedded in outer or RFC 3986 compound
  schemes (`javascript:`, `file:`, `git+https:`, `custom-https:`,
  `foo.http:`), followed by `net/url.Parse` requiring an `http`/`https`
  scheme and a non-empty hostname (`parsed.Hostname() != ""`). Other schemes
  (`javascript:`, `file:`, `ftp:`, `data:`, `mailto:`), bare hostnames,
  hostless port-only URLs (`http://:80/foo`), and deleted messages never
  emit OSC 8.
- **Sanitised escape payload:** every OSC 8 URI target passes through
  `textsafe.Display` to strip C0/C1 controls (including ESC/BEL/ST), DEL,
  invalid UTF-8 bytes, bidi controls, and U+2028/U+2029, and rejects
  whitespace or invalid UTF-8. URLs carrying explicit credentials (userinfo
  such as `user:pass@host` or explicit token parameters such as
  `access_token`, `oauth_token`, `refresh_token`, `client_secret`) are left
  unlinked rather than rewritten into `<redacted>` targets, so ordinary URLs
  with `?state=` or `?code=` query parameters and `#fragment` anchors keep
  their exact targets. Sanitisation runs both when building link fragments
  and as defence in depth at emit time in `writeFragment` and
  `renderFragment`. Shown text is left unchanged.
- **Per-line termination:** wrapping splits a long URL across rows by giving
  each row its own link fragment carrying the full target URL. Each row opens
  and closes its own OSC 8 sequence, so a hyperlink never spans a line break
  unterminated or bleeds into continuation indent padding.
- **Opt-out switch:** `hyperlinks` (env `TWI_HYPERLINKS`, default `true`)
  turns OSC 8 emission off for terminals or session recorders that mishandle
  hyperlinks.

## Amendment 2026-12-19: terminal-escape desktop notifications (OSC 9 / 777 / 99)

**Shared L0 notification sanitisation and fixed `twi: ` prefix.** The
notification sanitise-and-redact step previously private to
`internal/notify` moved to the L0 `internal/secret` kernel
(`secret.SanitizeNotificationText`, `secret.SanitizeNotification`, and
`secret.TerminalNotificationPayload`), keeping `internal/app` and
`internal/app/widget` free of an extra L3 delivery dependency while ensuring
both OS desktop notifications and terminal-escape notifications emit the same
cleaned text:

- **One sanitise+redact boundary:** both `internal/notify.Desktop` and
  `internal/app/widget.TerminalNotificationCommand` pass title and body
  through `secret.SanitizeNotification(..., termtext.Truncate)`, which runs
  `textsafe.Display` first (dropping C0/C1 controls including ESC/BEL/ST, DEL,
  invalid UTF-8 bytes, bidi overrides/isolates, and U+2028/U+2029), redacts
  credential-shaped values with `secret.Redactor`, collapses whitespace runs
  to single spaces, and truncates to `NotificationTitleCells` (96) and
  `NotificationBodyCells` (320) without splitting grapheme clusters.
- **Fixed `twi: ` prefix against OSC 9 overloading:** ConEmu and Windows
  Terminal overload OSC 9 payloads starting with `<digit>;` for terminal
  actions (such as progress bars or CWD changes). Every terminal notification
  built by `secret.TerminalNotificationPayload` always begins with the fixed
  `twi: ` prefix (even when the raw title is empty or consists solely of
  stripped control/bidi bytes), making `<digit>;` prefix injection and escape
  breakout impossible across OSC 9, OSC 777, OSC 99, and tmux/screen DCS
  passthrough.
- **Opt-in backend and pure `View()`:** `notification_backend` (env
  `TWI_NOTIFICATION_BACKEND`) defaults to `desktop` so existing behavior is
  unchanged and terminals whose environment heuristics report OSC 777 without
  enabling it (such as stock VTE or Windows Terminal without `allowOSC777`)
  do not silently drop notifications by default. Opt-in `terminal` and `auto`
  modes emit through Bubble Tea's `tea.Notify` command from `Update`, keeping
  `View()` pure.
