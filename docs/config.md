# Configuration

This document describes the configuration model for `twi`. The implemented parser is intentionally small and should be expanded deliberately as planned commands become real. For authentication details, read [auth.md](auth.md); for setup symptoms and fixes, read [troubleshooting.md](troubleshooting.md).

## Current State

- Config loading exists for flat `key = value` files, environment variables, and selected CLI overrides.
- `twi config show` and `twi config path` exist in the CLI.
- Mock chat is ready and does not require credentials or network access.
- Multi-channel live IRC read/send is partially shipped: `twi chat --channel <channel> [--channel other]`, `--channels a,b`, or no channel at all (which starts on the empty state and waits for `/channels`) validates startup credentials when Twitch OAuth validation is reachable, then can read, send, reply, and send `/me` actions when username/token credentials are configured.
- Twitch credentials are currently read from environment variables, the flat config file, or saved credentials on supported Unix platforms. Unix builds use the private credential file. Non-Unix builds keep saved credentials disabled. CLI flags currently override `--config` and `--channel`, not username or OAuth token values.
- Config output redacts OAuth tokens and client secrets.
- `twi doctor` diagnostics report the effective config file path, credential
  presence, Twitch OAuth identity/expiry/scope validation, refresh availability,
  username mismatch, selected feature modes, Twitch IRC, Helix and EventSub
  reachability, terminal hints, cache directory writability/pruning, the debug
  log, the history store and the build without printing token or client secret
  values.
- Redacted structured debug logging is opt-in through flat config, environment,
  or command flags for chat, login, and doctor. Debug records use curated fields
  for auth, network, asset, render, send, and connection diagnostics rather
  than raw transport structs or raw tag maps.
- Multi-channel UX is partially shipped: per-channel history, unread counts, scroll, drafts, replies, sends, local view filters, keyboard sidebar, command palette, optional mouse interactions, and selected-message inspect are current behavior.
- There is no terminal-image rendering path. Avatars, badges, Twitch emotes, and standard emoji always render as text: `[XY]` initials chips (or nothing when `avatar_mode = "off"`), compact badge labels, matched emote tokens, and native Unicode emoji glyphs. `avatar_mode` is the only remaining rendering-related config knob, and it only accepts `off` or `initials`.
- `twi setup` can create or update non-secret flat config values and hand off
  to login. On supported Unix platforms, `twi login` can run the OAuth
  browser/callback flow and save returned tokens without printing them through
  the restrictive credential-file fallback. Non-Unix builds keep saved
  credentials disabled and users should use environment variables or a private
  flat config file.
- The config file is a flat subset of TOML: no nested tables, dotted keys or
  multi-line arrays. [File Syntax](#file-syntax) lists exactly what it reads.

## Precedence

Effective config should be resolved in this order, highest priority first:

1. CLI flags for `--config`, `--channel`/`--channels`, `--record-history`,
   `--no-record-history`, `--debug-log`, and `--debug-log-path`. `--account NAME` selects a saved account instead, whose
   login, client ID and tokens then override environment and config token
   values ([auth.md](auth.md)).
2. Environment variables.
3. Config file.
4. Saved credential values for empty credential fields on supported Unix platforms.
5. Defaults.

This order lets users override local config for one command without editing files.
Empty environment variable values are ignored, which keeps isolated CI smokes
from masking config-file values with deliberately blank secret env vars.

## Setup Command

`twi setup` is the guided config path. Its flags and prompts set these keys:

- `twitch_username` (`--username LOGIN`)
- `twitch_client_id` (`--client-id ID`)
- `default_channels` (`--channel LOGIN`, repeatable, and `--channels A,B`)
- `enable_mouse` (`--enable-mouse[=bool]`)
- `avatar_mode` (`--avatar-mode MODE`)
- `animation_mode` (`--animation-mode MODE`)

It then writes every non-secret persisted setting of the effective config,
environment overrides included, as `twi login --write-default-config` does:
the keys above plus `twitch_redirect_url`, `theme_name` and the custom theme
colors, `stream_status_mode`, `emote_autocomplete_mode`, `message_layout`,
`badge_mode`, `highlight_emotes`, `full_username`, `hyperlinks`, and `notification_backend`. A value that came from
an environment variable is written to `config.toml` too. Setup does not write
the pane widths, `scrollback_limit`, the history recording settings
(`record_history`, `history_path`), or the debug settings; lines for them
already in the file stay as they are.

It never asks for or writes OAuth tokens, refresh tokens, callback codes, OAuth
state, authorization URLs, or client secrets. Existing secret lines in
`config.toml` are preserved unchanged if the file already has them, but setup
does not create or update those secret keys.

Interactive use:

```sh
twi setup
```

Automation-friendly use:

```sh
twi setup --non-interactive --username my_login --channel somechannel --avatar-mode initials --animation-mode fast
```

Credential handoff options:

```sh
twi setup --login
twi setup --login-dry-run
```

`--login` delegates to `twi login` after writing non-secret config. `--login-dry-run`
uses the login smoke path without opening a browser, starting a callback
listener, contacting Twitch, printing secrets, or writing credentials.

## Config Paths

Linux and macOS should follow XDG config rules:

```text
$XDG_CONFIG_HOME/twi/config.toml
~/.config/twi/config.toml
```

The cache directory is the platform cache directory, such as:

```text
$XDG_CACHE_HOME/twi
~/.cache/twi
```

Cache contents should include non-secret metadata and downloaded assets only, such as avatar, emote, badge, and emoji data.

On supported Unix builds, the credential fallback path is a separate private
file in the platform config directory:

```text
$XDG_CONFIG_HOME/twi/credentials.json
~/.config/twi/credentials.json
```

This fallback is not the flat `config.toml` file. On Unix builds, `twi`
creates the containing directory with `0700` permissions and the credential file
with `0600` permissions. It accepts an existing directory at `0700` or stricter
(for example `0500`) and an existing file at `0600` or stricter (for example
`0400`). It
rejects any permission bit beyond those, any set-user-ID, set-group-ID or sticky
bit, and symlinks at the credential directory or file path, and it opens
existing credential files with no-follow protection. A too-open file blocks
loading, but `twi login` can still replace it with a `0600` file and
`twi logout` (or `twi account remove NAME`) can still delete it, though it
cannot revoke the unreadable token. A too-open
directory blocks every credential operation. See
[the credential storage rule](auth.md#credential-storage-boundary). These
guarantees are Unix file-mode and no-follow guarantees.

Non-Unix platforms keep saved credentials disabled. On those platforms,
use environment variables or a private flat config file for Twitch credentials.
`twi doctor` reports disabled saved credential persistence as a warning, and
`twi login` exits with a redacted actionable error before opening the browser.

## Environment Variables

Supported variables:

| Variable | Secret | Purpose |
| --- | --- | --- |
| `TWI_TWITCH_USERNAME` | No | Twitch login for IRC auth. Usually unnecessary: `twi chat` derives the login from whoever the OAuth token belongs to, and only falls back to this value when token validation cannot reach Twitch. A value naming a different account is reported as stale and ignored. |
| `TWI_TWITCH_OAUTH_TOKEN` | Yes | Twitch IRC OAuth token with `chat:read` for live reads and `chat:edit` for composer sends. |
| `TWI_TWITCH_REFRESH_TOKEN` | Yes | Refresh token used, with the client ID, to refresh the access token after an auth failure. Refreshed tokens are saved through the supported credential store when available; otherwise they stay in memory for the current process with a warning. |
| `TWI_TWITCH_CLIENT_ID` | Usually no | Twitch app client ID for Helix/API calls. |
| `TWI_TWITCH_CLIENT_SECRET` | Yes | Client secret used by browser `twi login`, and by token refresh for a confidential Twitch application. A public client refreshes without it. |
| `TWI_TWITCH_REDIRECT_URL` | No | Default localhost OAuth callback URL for `twi login`, used when `--redirect-uri` is not passed explicitly. An explicit `--redirect-uri` flag still wins. |
| `TWITCH_USERNAME` | No | Dotenv alias for Twitch login. Canonical `TWI_TWITCH_USERNAME` wins if both are set. |
| `TWITCH_ACCESS_TOKEN` | Yes | Dotenv alias for OAuth token. A missing `oauth:` prefix is added for IRC use. Canonical `TWI_TWITCH_OAUTH_TOKEN` wins if both are set. |
| `TWITCH_REFRESH_TOKEN` | Yes | Dotenv alias for refresh token. Used, with the client ID, to refresh the access token after an auth failure. Refreshed tokens are saved through the supported credential store when available; otherwise they stay in memory for the current process with a warning. |
| `TWITCH_CLIENT_ID` | Usually no | Dotenv alias for client ID. |
| `TWITCH_CLIENT_SECRET` | Yes | Dotenv alias for client secret. |
| `TWITCH_REDIRECT_URL` | No | Dotenv alias for the OAuth callback URL. Canonical `TWI_TWITCH_REDIRECT_URL` wins if both are set. |
| `TWI_DEFAULT_CHANNELS` | No | Default channel list. |
| `TWI_ENABLE_MOUSE` | No | Enable or disable terminal mouse reporting and mouse shortcuts. |
| `TWI_AVATAR_MODE` | No | Avatar rendering mode: `off` or `initials`. There is no image mode. |
| `TWI_ANIMATION_MODE` | No | Animation behavior: gradient motion, pulsing status/message indicators, scene-switch flash, staged startup splash, and command-palette typewriter reveal, in addition to chat-row reveal speed. |
| `TWI_THEME_NAME` | No | Active theme: one of the 57 built-in preset names, or `custom` to use the `TWI_THEME_*` hex fields below. Defaults to `claude`. |
| `TWI_MESSAGE_LAYOUT` | No | Chat message arrangement: `inline` (author and text on one row), `grouped` (author header row with text indented beneath, repeated authors collapsed), or `compact` (no avatars, timestamps, or badges). Defaults to `inline`. |
| `TWI_BADGE_MODE` | No | Badge rendering beside usernames: `glyph` (single-cell icons), `text` (`[mod]` labels), or `off`. Defaults to `glyph`. |
| `TWI_HIGHLIGHT_EMOTES` | No | Draw emotes on a tinted chip background. Emoji never get a chip. Defaults to `true`. |
| `TWI_FULL_USERNAME` | No | Append the login when it differs from the display name (`アリス (alice_l)`). Defaults to `false`. |
| `TWI_HYPERLINKS` | No | Wrap matched `http`/`https` URLs in OSC 8 clickable hyperlinks (config key `hyperlinks`). Defaults to `true`. Set `false` for terminals or session recorders that mishandle OSC 8. |
| `TWI_NOTIFICATION_BACKEND` | No | Focus-aware system-event notification backend (config key `notification_backend`): `desktop` (default: OS notifier `notify-send`/`osascript`/PowerShell with bell fallback), `terminal` (terminal escape sequences via OSC 99/777/9, useful over SSH, in `tmux`, or in containers), or `auto` (OS notifier when installed and working, else terminal escapes). |
| `TWI_SIDEBAR_WIDTH` | No | Channel sidebar width in columns. `0` (default) sizes it from the terminal width. Clamped to 12-40, and further reduced if the terminal cannot spare it. |
| `TWI_ACTIVITY_WIDTH` | No | Activity column width in columns. `0` (default) sizes it from the terminal width. Clamped to 16-60, and further reduced if the terminal cannot spare it. |
| `TWI_SCROLLBACK_LIMIT` | No | Messages retained per channel. Older messages are dropped once the limit is passed. Defaults to `2000`; `0` keeps everything, at the cost of a repaint that slows down as the buffer grows. |
| `TWI_RECORD_HISTORY` | No | Automatically record live `twi chat` sessions to local history when `true` (config key `record_history`). Defaults to `false`. Skipped silently under `--mock` or `--history`, disabled for one run by `--no-record-history`, and degrades to unrecorded with a status notice when another writer holds the store. |
| `TWI_HISTORY_PATH` | No | Private history database path used when `record_history` is enabled (config key `history_path`). Defaults to the standard history store in the state directory when empty. Credential-shaped path values are redacted from `twi config show`. |
| `TWI_THEME_BACKGROUND` / `TWI_THEME_FOREGROUND` / `TWI_THEME_ACCENT` / `TWI_THEME_MUTED` / `TWI_THEME_BORDER` / `TWI_THEME_SURFACE` / `TWI_THEME_WARNING` / `TWI_THEME_ERROR` / `TWI_THEME_SUCCESS` | No | Custom palette hex values, only applied when `TWI_THEME_NAME=custom`. |
| `TWI_STREAM_STATUS_MODE` | No | Enables (`auto`, default) or disables (`off`) polling Twitch Helix "Get Streams" for the status bar's real LIVE indicator. Requires `TWI_TWITCH_CLIENT_ID`/`TWI_TWITCH_OAUTH_TOKEN` either way. |
| `TWI_EMOTE_AUTOCOMPLETE_MODE` | No | Enables (`auto`, default) or disables (`off`) fetching real Twitch global/channel emotes for the Ctrl+E picker. Requires Twitch API credentials either way; `--mock` always uses a built-in sample list regardless of this setting. |
| `TWI_DEBUG_LOG` | No | Enables redacted structured debug logging when set to a true boolean value. Defaults to disabled. |
| `TWI_DEBUG_LOG_PATH` | No | Debug log file path. If omitted while logging is enabled, `twi` writes `debug.log` under the platform cache directory. Credential-shaped path values are redacted from config and diagnostic output. |

## Mode Values

Avatar modes:

- `off`: hide the avatar chip.
- `initials` (default): show a `[XY]` initials chip derived from the author's
  display name next to each chat message.

There is no image mode for avatars, badges, emotes, or emoji; all of them
always render as text.

Animation modes:

- `off`
- `reduced`
- `fast`

Theme names (`theme_name`), 57 presets; `twi profile list` prints them and `twi profile set NAME` saves one:

- Dark: `claude` (default), `codex`, `btop`, `nord`, `dracula`, `gruvbox`,
  `solarized-dark`, `monokai`, `one-dark`, `tokyo-night`, `catppuccin-mocha`,
  `catppuccin-macchiato`, `catppuccin-frappe`, `rose-pine`, `rose-pine-moon`,
  `everforest`, `kanagawa`, `ayu-dark`, `ayu-mirage`, `night-owl`,
  `palenight`, `synthwave-84`, `oceanic-next`, `nightfox`, `zenburn`,
  `cobalt2`, `horizon`, `mono`, and the near-black presets authored for twi:
  `neon-tokyo`, `vaporwave`, `hotline`, `ultraviolet`, `cyberpunk`, `matrix`,
  `toxic`, `amber-crt`, `midnight-ember`, `blood-moon`, `deep-ocean`,
  `arctic-neon`, `carbon`, `plasma`, `sapphire`, `orchid`, `ruby`, `magma`,
  `bullion`, `emerald-noir`, `mint-noir`, `abyss`, `spectre`, `obsidian`
- Light: `catppuccin-latte`, `rose-pine-dawn`, `gruvbox-light`,
  `solarized-light`, `github-light`
- `custom`, using the `theme_background`/`theme_foreground`/`theme_accent`/
  `theme_muted`/`theme_border`/`theme_surface`/`theme_warning`/`theme_error`/
  `theme_success` hex fields, which `twi profile set custom` sets with the
  matching `--background`, `--foreground`, `--accent`, `--muted`, `--border`,
  `--surface`, `--warning`, `--error` and `--success` flags

Stream status mode (`stream_status_mode`) and emote autocomplete mode
(`emote_autocomplete_mode`):

- `auto` (default): enabled when Twitch API credentials are present
- `off`: disabled regardless of credentials

Notification backend (`notification_backend`):

- `desktop` (default): deliver focus-aware system-event notifications through
  the host OS notifier (`notify-send`, `osascript`, or PowerShell) and fall
  back to a terminal bell on failure.
- `terminal`: emit terminal-escape notifications through Bubble Tea (OSC 99,
  OSC 777, or OSC 9 depending on terminal detection, wrapped in tmux/screen
  passthrough when running inside a multiplexer) with every payload sanitised,
  secret-redacted, and prefixed with `twi: `. Best suited for SSH, `tmux`, and
  containers without a desktop notification daemon. Note that terminal support
  is best-effort: `tmux` needs `set -g allow-passthrough on`, and terminals
  whose heuristics report OSC 777 support without enabling it (such as stock
  VTE or Windows Terminal without `allowOSC777`) drop notifications silently.
- `auto`: use the OS desktop notifier when its platform command is installed
  and succeeds, and fall back to terminal-escape notifications otherwise.

The current parser accepts mode values as strings. Animation mode currently supports `off`, `reduced`, and `fast`; `twi setup` rejects other animation modes, and `twi doctor` warns when a config file contains one. `avatar_mode` only accepts `off` or `initials`; `twi setup` rejects other values, and `twi doctor` warns when a config file contains one. Unknown `avatar_mode`, `theme_name`, `stream_status_mode`, or `emote_autocomplete_mode` values fall back to their defaults and are reported by `twi doctor`'s feature-modes check.

### Setting-value warnings

A setting value twi cannot use does not stop loading. A value its setting
cannot parse (`enable_mouse = ture`, `TWI_SIDEBAR_WIDTH=abc`) keeps the
previous value. An unknown mode keeps the value, and its consumer falls back
to the default. A custom theme color that is not a hex color (`#rgb` or
`#rrggbb`) is left unstyled.

- `twi chat`, `twi login` and `twi logout` print one `warning:` line per
  problem on stderr. A rejected value names its source (`<file>:<line>` or
  `env:<NAME>`), the value as given and the value kept, for example
  `warning: /path/config.toml:3: enable_mouse = "ture": not true or false; keeping true`.
  An unknown mode reads `avatar_mode = "bogus": unknown value`. An invalid
  custom color reads
  `theme_accent is not a hex color (#rgb or #rrggbb); that color is left unstyled`.
- `twi doctor` lists rejected values and invalid custom colors on its
  `config file` line when the config file exists and loads, and unknown
  modes on its `feature modes` line.
- The other subcommands load the config without printing these warnings.

## File Syntax

`config.toml` is read by a small flat parser, not a TOML decoder. It reads
this subset:

- One `key = value` per line. Blank lines and lines starting with `#` are
  skipped, and a `#` outside quotes starts a comment that runs to the end of
  the line.
- A line starting with `[`, such as `[twitch]`, is a table header and is
  skipped. The keys under it are read by their flat names, as if it were not
  there.
- A value is a double-quoted string, unescaped like a Go string literal
  (`\"`, `\\`, `\n`; twi writes values this way), a single-quoted string
  taken as written, or a bare word or number. One pair of surrounding quotes
  is removed, and a quoted value is always a string, even `"[x]"`.
- Booleans are `true` or `false`. The pane widths and `scrollback_limit` are
  whole numbers.
- `default_channels` takes a comma-separated string (`"alpha,beta"`) or an
  unquoted array on one line (`["alpha", "beta"]`). A channel name cannot
  hold a bracket, so a quoted list in brackets (`"[alpha, beta]"`) is read
  as the same channels.
- An unknown key is ignored, so a config written by a newer twi still loads
  in an older one.

It does not read:

- Multi-line arrays. A value that opens `[` with no `]` on the same line
  fails the load with
  `<file>:<line>: multi-line arrays are not supported; write the list on one line`.
- Dotted keys, such as `twitch.username = "my_login"`. The line is ignored
  with a warning, reported like a
  [setting-value warning](#setting-value-warnings):
  `<file>:<line>: "twitch.username": nested/dotted keys are not supported; the line is ignored`.
- Multi-line strings (`"""` or `'''`), inline tables (`{ ... }`) and dates.

A line with no `=` fails the load with `<file>:<line>: expected key = value`.

## Example Config

This example matches the current flat parser. A richer TOML schema can be added later if needed.

```toml
twitch_username = "my_login"
twitch_oauth_token = ""
twitch_refresh_token = ""
twitch_client_id = ""
twitch_client_secret = ""
twitch_redirect_url = ""
default_channels = "somechannel"
enable_mouse = true
avatar_mode = "initials"
animation_mode = "fast"
message_layout = "inline"
badge_mode = "glyph"
highlight_emotes = true
full_username = false
hyperlinks = true
notification_backend = "desktop"
sidebar_width = 0
activity_width = 0
scrollback_limit = 2000
record_history = false
history_path = ""
theme_name = "claude"
theme_background = ""
theme_foreground = ""
theme_accent = ""
theme_muted = ""
theme_border = ""
theme_surface = ""
theme_warning = ""
theme_error = ""
theme_success = ""
stream_status_mode = "auto"
emote_autocomplete_mode = "auto"
debug_logging = false
debug_log_path = ""
```

Do not paste a real token into shared docs, commits, logs, or support issues.
Shared config examples should leave secret values empty. Prefer `twi login` for
saved tokens on supported Unix platforms. If you keep credentials in this flat
config file too, keep the file private to your user account, for example with
`chmod 600`. `twi` does not automatically migrate values out of `config.toml`,
and flat config values still take precedence over saved credentials.

## CLI Commands And Flags

[cli.md](cli.md) is the generated reference of every command and flag. Implemented CLI commands include:

```sh
twi chat --channel <channel>
twi chat --mock
twi config show
twi config path
twi doctor
twi login
twi profile list
twi profile show
twi profile set <name>
twi setup
```

Debug logging flags are available on commands that can produce runtime
diagnostics:

```sh
twi chat --mock --channel demo --debug-log
twi chat --channel somechannel --debug-log --debug-log-path /tmp/twi-debug.log
twi login --debug-log
twi doctor --debug-log
```

`--debug-log=false` explicitly disables logging for that command even if
`TWI_DEBUG_LOG=true` or `debug_logging = true` is configured. Debug logs are
JSON lines written to a private file opened with create mode `0600`; parent
directories are created with `0700` when needed. Existing debug-log files that
are directories, symlinks, or allow group/other access are rejected. Unix builds
open existing debug-log files with a no-follow final path and validate the
opened file descriptor; non-Unix builds do not claim Unix no-follow or exact
ACL guarantees beyond the paths they can observe before and after open. Records
redact OAuth access tokens, refresh tokens, client secrets, bearer authorization
headers, callback codes/state, credential-shaped URL query values, and explicit
config secrets.
They also avoid raw `%+v`/`%#v` dumps of `ConnectionState`, `ChatMessage`,
raw IRC events, transport events, send results, raw tag maps, source URLs, and
transport errors. Review logs before sharing anyway because they can still
include non-secret identifiers such as channel names, message IDs, usernames,
event counts, and hostnames.

`twi login` is implemented as a browser/local-callback OAuth flow with a
`--dry-run` explanation path. Successful logins save credentials through the
restrictive fallback-file store on supported Unix builds; non-Unix builds keep
environment variables and private flat config files as the supported credential
path. `twi setup` is implemented for non-secret settings and login handoff.
Twitch IRC chat is current when username, OAuth token, and at least one channel
are configured. Live avatar/emote/badge metadata lookups are current for
enabled asset kinds when config, credentials, and cache writability allow it;
rendering itself is always text (initials chips, badge labels, emote tokens,
Unicode emoji), so there is no terminal capability gate.
Multi-channel sidebar, command palette, selected-message inspect, and optional
mouse controls are current app behavior. Future flags for auth and mode
settings should follow the precedence rules above.

## Redacted Config Output

`twi config show` should print the effective non-secret configuration. For secrets, it should print only presence or a redacted placeholder:

```text
twitch_username = "my_login"
twitch_oauth_token = "[redacted]"
twitch_refresh_token = "[redacted]"
twitch_client_secret = "[redacted]"
```

It should not print token prefixes, token suffixes, or raw client secrets.

## Doctor Output

`twi doctor` prints one `[ok]` or `[warn]` line per diagnostic. Warnings do not
make the command fail; they identify missing credentials, missing config files,
unknown terminal capabilities, failed token
validation, or other degraded optional behavior.

The current diagnostics include:

- The build: twi version and VCS revision, as `twi version` prints them, and
  the Go release and GOOS/GOARCH it was built with.
- Config file path existence/readability. When the file loads with warnings,
  such as a setting value twi cannot use or an invalid custom theme color
  (see [Setting-value warnings](#setting-value-warnings)), this line is a
  warning that lists them, joined by `; `.
- Saved credential-store presence, including the Unix credential-file path on
  supported builds.
- Twitch username, OAuth token, client ID, and client secret presence.
- Channel count, with a warning when no channel is configured.
- Token validation status, including Twitch identity, required and granted
  scopes, expiry, username mismatch, refresh availability, cancellation, and
  API-error states.
- Twitch reachability: a TLS handshake, with no request, to IRC chat
  (`irc.chat.twitch.tv:6697`), the Helix API (`api.twitch.tv:443`) and
  EventSub (`eventsub.wss.twitch.tv:443`), all at once within one 800 ms
  timeout.
- Terminal, true-color/256-color, configured mouse support, and mouse
  capability hints from environment variables.
- Cache directory writability, checked on Unix without writing anything. A
  missing cache directory is fine: twi creates it when first needed.
- A leftover `assets` directory under the cache from the removed image
  renderer, with its file count and size. Doctor only reports it; delete it
  yourself.
- The debug log: disabled, with how to enable it and the file it would write,
  or enabled, with its path and size.
- The default history store's path and size, read with a stat only; `twi
  history status` reports its coverage.
- Selected avatar, animation, theme, stream-status, and
  emote-autocomplete modes, warning on unrecognized values.
- Stream-status polling readiness (`stream_status_mode` plus Twitch API
  credential presence) for the status bar's real LIVE indicator.

Secrets are never included in doctor details. OAuth tokens and client secrets
are redacted from validation and probe errors before output is formatted.

Twitch IRC exposes connect, reconnect, and disconnect callbacks for the
connection, not for each joined channel. `twi` copies those connection-level
states onto the configured channel states; channel-specific notices and chat
messages still route by their normalized channel names.
The TUI reconnects by itself after a connection drops, with backoff capped at
16 seconds, for as long as the outage lasts; only an authentication failure
ends the session.
Manual reconnect (`ctrl+r` or the command palette) restarts the live IRC source
by closing the active transport before creating the replacement, while keeping
per-channel history, drafts, reply selection, scroll, and unread state in the
TUI model. It has 30 seconds, the startup connect budget, because it starts a
whole new session and joins every channel again.

## Current vs Future Behavior

Current behavior:

- Load username and OAuth token from env/config and saved credentials on
  supported Unix platforms.
- Load channel names from `--channel`/`--channels`, `TWI_DEFAULT_CHANNELS`, or config. Channels opened later from `/channels` are session-only and are not written back to config.
- Save display toggles and theme picker changes made in the TUI to `config.toml`. Runtime UI changes write only the UI keys, each with the session's current value, including a value set by a `TWI_*` UI variable such as `TWI_THEME_NAME`. `default_channels`, the account keys and every other line stay as the file has them, so a `--channel` flag or an environment value for a non-UI key is never written back.
- Load animation mode.
- Load avatar mode (`off` or `initials`).
- Load debug logging controls from config/env/CLI and write redacted JSON debug
  logs when explicitly enabled.
- Save successful `twi login` results through the supported credential store.
- Persist refreshed live IRC OAuth tokens through the supported credential
  store after auth refresh succeeds, with in-memory fallback and a redacted
  warning when saving is unavailable or fails.
- Create or update non-secret config with `twi setup`.
- Look up live avatar/badge/emote metadata for visible authors when config,
  credentials, and cache checks pass, while always rendering avatars, badges,
  emotes, and emoji as text.
- Redact secrets in all config output.
- Report effective diagnostics through `twi doctor` without requiring
  credentials.

Future target:

- Cache sizing and pruning configuration.

## Automation and durable history

Producer, consumer, foreground recorder, and local history commands are implemented
through UI-independent services and explicit public DTOs. See [Automation](automation.md) for
capabilities, examples, coverage/cursor guarantees, retention, and validation limits.
Live Twitch observation parity requires controlled credentialed validation.

Nonpositive `scrollback_limit` values use the default 2,000-message cap. The TUI
never selects unlimited scrollback accidentally. Pending sends are bounded at
100 per channel; queue pressure keeps the draft and shows feedback.
