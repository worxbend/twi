# Architecture Decision Records

Each ADR records one decision, its context, and its consequences at the time
it was made. They are historical documents: later changes are recorded by
adding a note here or writing a new ADR, not by editing an old one into
agreement with the current code.

## Verifying an ADR against the code

Two things in this directory cannot be taken at face value.

**Older ADR citations refer to an earlier unpublished `PLAN.md`.** ADRs 0001, 0003, 0004, 0005, and 0006
cite it as the source of a requirement. That earlier plan was an untracked working document
(`.gitignore` line 43) and was never published, so those citations are
historical context rather than references a contributor can follow. Treat the
stated requirement as the ADR author's summary of it. The current [automation plan](../../PLAN.md) is a separate document.

**Some ADRs describe designs that were never built.** Check the code before
relying on an ADR's specifics. `go list -deps ./internal/<pkg>` settles any
question about which packages actually depend on which.

## Status notes

- **0002 — Wrap Helix identity and asset APIs.** The decision as written
  proposes a single `IdentityAssetClient` interface, possibly backed by
  `github.com/nicklaw5/helix/v2`. Neither exists. `internal/broadcast` instead
  defines ten narrow, separately-faked interfaces (`StreamLookup`,
  `GameLookup`, `ChannelManager`, `ClipManager`, `MarkerManager`,
  `FollowerLookup`, `SubscriptionLookup`, `FollowedChannelLookup`,
  `UserLookup`, `ModeratedChannelLookup`), and emote autocomplete reads chat
  assets through `assets.EmoteLister`. `internal/twitch/helix` implements each
  one with an injectable endpoint and HTTP client, over a hand-rolled Helix
  layer with no third-party Helix dependency. The shipped design is the
  better one — it keeps consumers depending only on the calls they make, and
  every client is testable against `httptest` with no network — but it was
  never written up. The ADR's *intent* (wrap Helix behind app-owned
  interfaces rather than leaking a vendor client into the app) holds; its
  *mechanism* does not.

- **0003 — Use Kitty graphics as the first image protocol.** Superseded.
  Terminal-graphics image rendering was removed in commit `22f5af9`; assets
  render as text, initials, and Unicode fallbacks only.

- **0007 — Automation commands/output.** Accepted; explicit CLI modes and schema v1 DTOs.
- **0008 — Local history/coverage/cursors.** Accepted; SQLite WAL capture and replay.
- **0009 — Acceptance/auth/transport.** Accepted; Helix receipts, capability auth, and explicit EventSub reads.
- **0010 — Explicit accounts and shared live runtime.** Accepted. Its
  composition part (the cli runner constructing concrete adapters) is
  superseded by 0011: `internal/bootstrap` becomes the composition root, and
  the runner stays as the per-invocation command adapter.
- **0011 — Bounded contexts and layering.** Accepted; context map, layers,
  allowed import edges, and migration order. Terms are defined in the
  [glossary](../glossary.md). Enforced by `internal/archtest` (T-002, T-003).
- **0012 — Terminal text sanitisation.** Accepted; adapters make normalized
  `twitch.Event` text display-safe at ingest, and the render strip stays as
  defence in depth. Enforced by the adapter escape tests (T-029).
- **0013 — One private-file policy.** Accepted; `internal/privatefs` owns
  every private-file check, lock and atomic write, with per-package policies
  that keep today's rules. A symlinked ancestor is followed only when just
  the user or root could have changed it (T-075).
