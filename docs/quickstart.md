# Quickstart

This guide assumes nothing except a terminal and either Go or Docker. It keeps to what `twi` can do today. For the full documentation map, read [index.md](index.md); for failure diagnosis, read [troubleshooting.md](troubleshooting.md).

## 1. Pick Your Path

Use Go when you are developing the project:

```sh
go run ./cmd/twi --help
```

Use Docker when you want a clean packaged run:

```sh
docker build -t twi:local .
docker run --rm twi:local --help
```

## 2. Run Mock Chat First

Mock mode is ready today and is the friendly sandbox. No Twitch account, no token, no network access.

```sh
go run ./cmd/twi chat --mock --channel demo
```

Docker:

```sh
docker run --rm -it twi:local chat --mock --channel demo
```

Compose:

```sh
docker compose run --rm mock
```

## 3. Learn The Keys

| Key | Action |
| --- | --- |
| `ctrl+p` | Open or close the command palette. |
| `i` / `o` / `a` | Focus the composer and start typing. |
| `esc` | Leave the composer for the chat view (draft kept). |
| `tab` | Move focus between chat, composer, and the channel sidebar. |
| `j` / `k` | Select the next/previous message, or move the sidebar highlight. |
| `space` `c` | Open the `/channels` picker. |
| any key during the splash | Skip the startup animation. |
| `space` `e` | Show or hide the channel sidebar. |
| `space` `a` | Show or hide the Activity column. |
| `<` / `>` | Resize the pane you are in: the Activity column normally, or the channel sidebar while it has focus. Chat absorbs the difference. |
| `=` | Reset both side panes to sizing themselves from the terminal width. |
| `space` `x` | Close the active channel. |
| `[` / `]` | Switch the active channel from chat focus. |
| `?` | Expand or collapse help. |
| `pgup` / `pgdown` | Scroll chat history. |
| `up` / `down` | Select a message. |
| `1` / `2` / `3` / `4` | Toggle local filters for mentions, broadcaster/mod/VIP messages, notices, and errors from chat focus. |
| `0` | Reset active-channel message filters. |
| `r` | Reply to the selected message. |
| `K` | Open or close the selected-message inspect panel. |
| `y` | Copy the selected message's text to the clipboard (OSC 52, write-only, sanitised and secret-redacted). |
| `Y` | Copy the selected message's author login to the clipboard (OSC 52, write-only). |
| `u` | Copy the selected message's first `http`/`https` link to the clipboard (OSC 52, write-only). |
| `ctrl+g` | Cycle the message layout: `grouped`, `inline`, `compact`. Saved to config. |
| `ctrl+b` | Cycle badge style: `glyph`, `text`, `off`. Saved to config. |
| `ctrl+y` | Toggle the highlight chip behind emotes (emoji never get one). Saved to config. |
| `ctrl+n` | Toggle full usernames (`DisplayName (login)`). Saved to config. |
| `@` + `tab` | Complete a chatter's name from the live roster (works at the cursor anywhere in the draft). |
| `left` / `right` | Move the composer cursor one grapheme cluster at a time (including emoji, ZWJ sequences, combining marks, and CJK). |
| `home` / `ctrl+a` | Jump to the start of the composer line. |
| `end` / `alt+e` | Jump to the end of the composer line (`ctrl+e` stays bound to the emote picker). |
| `alt+b` / `alt+f` (`ctrl+left` / `ctrl+right`) | Move the composer cursor one word left or right. |
| `ctrl+w` / `alt+backspace` | Delete the word before the cursor. |
| `delete` | Delete the grapheme cluster at the cursor. |
| `ctrl+u` | Clear the composer line. |
| `up` / `down` (in composer) | Recall previously sent messages for the active channel (when `@mention` autocomplete is not open, stashing any unsent draft). |
| `ctrl+e` | Open or close the emote picker. |
| `ctrl+t` | Open or close the theme picker with live preview. |
| `ctrl+l` | Clear the active channel's local chat history. Press twice — the first press asks, any other key cancels. |
| `ctrl+r` | Request a reconnect when the active chat source supports it. |
| `enter` | Send the composer text when connected live, or run the highlighted picker entry. |
| `/channels` | Open the channel picker, or `/channels somechannel` to open one directly. |

Searchable pickers and `@mention` autocomplete rank matches deterministically by
tier (**exact > prefix > word start > substring**) and preserve their existing
order on ties. While the composer has focus, the bottom help bar lists the
composer editing keys automatically.

Mouse support is enabled by default: click tabs, sidebar channels (or their
`✕` to close), palette and picker rows, the composer, and messages; scroll chat
with the wheel. Disable it with `enable_mouse = false` or
`TWI_ENABLE_MOUSE=false`. Keyboard workflows remain the primary path.

Clipboard copy (`y`, `Y`, `u`, also in the command palette and inspect view)
uses write-only OSC 52 and never reads the clipboard; copied values are
sanitised and secret-redacted first
([ADR 0012](adr/0012-terminal-text-sanitisation.md)). Some terminals ignore
OSC 52, and `tmux` requires `set -g set-clipboard on` to forward copies.

## 4. Configure Live Twitch Chat

> `twi` uses **your own** Twitch application, not a bundled one. To have
> `twi login` fetch a token, or to use any Twitch-API feature (Stream Info,
> markers, `/clip`, follower/sub counts, emote autocomplete), first register an
> app and set its client ID/secret — see
> [register-twitch-app.md](register-twitch-app.md). If you already have a chat
> OAuth token, the username + token path below is enough to read and send.

Live mode is partially shipped: it supports one or more Twitch channels over IRC with startup token validation when Twitch OAuth validation is reachable, read, send, selected-message replies, `/me` actions, keyboard-first channel switching/sidebar state, command palette actions, optional mouse controls, and selected-message inspect diagnostics. `twi setup` can write non-secret config values and hand off to login. On supported Unix platforms, `twi login` can validate an OAuth browser/callback flow and save returned tokens through the restrictive credential-file fallback without printing them. Non-Unix builds keep saved credentials disabled.

You need:

- An IRC OAuth token. Your login name is derived from it, so
  `twitch_username` is optional and only used as a fallback when Twitch's
  token validation endpoint is unreachable.
- `chat:read` scope to read chat.
- `chat:edit` scope to send chat.

Definitive malformed, expired, wrong-user, or missing-scope token states stop
live startup before IRC connects. If Twitch OAuth validation itself is
temporarily unreachable, `twi chat` warns and lets IRC authentication decide.

Username/token credentials currently come from environment variables, the flat config file, or saved credentials on supported Unix platforms. Environment and flat config values take precedence over saved credentials. CLI flags currently override channels and config path, not username or token values; `--account NAME` instead selects a saved account, whose tokens then replace environment and flat config token values.

Guided setup:

```sh
go run ./cmd/twi setup
```

Automation-friendly setup:

```sh
go run ./cmd/twi setup --non-interactive --username your_twitch_login --channel somechannel --avatar-mode initials --animation-mode fast
```

Setup does not ask for or write OAuth tokens, refresh tokens, callback codes,
OAuth state, authorization URLs, or client secrets. To hand off to login after
writing non-secret config, add `--login`; to exercise the bounded smoke path,
add `--login-dry-run`.

To check the login command without browser, network, or credentials:

```sh
go run ./cmd/twi login --dry-run
```

For the real OAuth flow, set `TWITCH_CLIENT_ID`/`TWITCH_CLIENT_SECRET` or the
canonical `TWI_TWITCH_CLIENT_ID`/`TWI_TWITCH_CLIENT_SECRET` names and register
`http://localhost:1337/api/connect/twitch/callback` on the Twitch app. If your
Twitch app already uses another localhost callback, pass it exactly, for
example:

```sh
go run ./cmd/twi login --redirect-uri http://127.0.0.1:17643/oauth/twitch/callback
```

In the Twitch developer console, click **Add** after entering the callback URL,
then click **Save**. The registered value and `--redirect-uri` value must match
exactly, including `localhost` versus `127.0.0.1`, port, path, scheme, and
trailing slash.

On supported Unix platforms, the command validates returned tokens, saves them privately, and
never prints them. The credential file fallback uses a separate private
`credentials.json` under a `0700` platform config directory with `0600` file
permissions, symlink rejection, and no-follow file opens. Non-Unix builds keep
saved credentials disabled; use environment variables or a private flat config
file there.

Environment variable setup:

```sh
export TWITCH_USERNAME="your_twitch_login"
export TWITCH_ACCESS_TOKEN="<oauth token from Twitch>"
export TWI_DEFAULT_CHANNELS="somechannel"
```

Then run:

```sh
go run ./cmd/twi chat --channel "$TWI_DEFAULT_CHANNELS"
go run ./cmd/twi chat --channel onechannel --channel anotherchannel
go run ./cmd/twi chat --channels onechannel,anotherchannel
go run ./cmd/twi chat   # start with none, then /channels
```

Docker:

```sh
docker run --rm -it \
  -e TWITCH_USERNAME \
  -e TWITCH_ACCESS_TOKEN \
  twi:local chat --channel "$TWI_DEFAULT_CHANNELS"
```

The app also accepts the older canonical names `TWI_TWITCH_USERNAME` and `TWI_TWITCH_OAUTH_TOKEN`. If you use `TWITCH_ACCESS_TOKEN` without the `oauth:` prefix, `twi` adds the prefix before opening Twitch IRC.

If `TWITCH_CLIENT_ID` and `TWITCH_REFRESH_TOKEN` are set, `twi` refreshes the token and retries when Twitch IRC rejects the access token during login. A confidential Twitch application also needs `TWITCH_CLIENT_SECRET`; a public client refreshes without one. On supported Unix platforms, refreshed tokens are saved through the private credential store. If saving is unavailable or fails, `twi` keeps the refreshed tokens in memory for the current chat session and reports a redacted warning. It does not write refreshed tokens back to `.env`.

## 5. Use A Config File Instead

Ask `twi` where it expects config:

```sh
go run ./cmd/twi config path
```

Create that file with flat `key = value` lines:

```toml
twitch_username = "your_twitch_login"
twitch_oauth_token = ""
twitch_refresh_token = ""
default_channels = "somechannel"
avatar_mode = "initials"
animation_mode = "fast"
```

The parser is intentionally small right now. Do not use nested TOML tables yet.
Prefer `twi setup` for non-secret config values and `twi login` for saved
tokens. Leave secret values empty in shared examples. If you keep any flat
config that contains real tokens, keep it private to your user account, for
example with `chmod 600`; flat config values still take precedence over saved
credentials.

## 6. Diagnose Before Blaming The Terminal

Run:

```sh
go run ./cmd/twi doctor
```

Docker:

```sh
docker run --rm twi:local doctor
```

`doctor` reports config, credential presence, Twitch OAuth identity/expiry/scope validation, refresh availability, stale-username warnings, terminal hints, cache writability, and Twitch IRC reachability. It does not print raw OAuth tokens or client secrets.

## 7. Use The Dotfile Shape

For Docker Compose, copy the tracked template:

```sh
cp .env.example .env
$EDITOR .env
docker compose run --rm live
```

The template uses this shape:

```dotenv
TWITCH_CLIENT_ID=your_client_id_here
TWITCH_CLIENT_SECRET=your_client_secret_here
TWITCH_ACCESS_TOKEN=paste_token_in_your_private_env_file
TWITCH_REFRESH_TOKEN=paste_refresh_value_in_your_private_env_file
TWITCH_USERNAME=your_twitch_login_here
TWITCH_CHANNEL=somechannel
```

`.env` is ignored by git. Keep the real file local.

## 8. Build A Local Binary

```sh
go build -o bin/twi ./cmd/twi
./bin/twi chat --mock --channel demo
```

## Common Fixes

`missing Twitch credentials`: Run `twi setup` for username/channels and `twi login` for saved OAuth credentials, set `TWITCH_USERNAME` and `TWITCH_ACCESS_TOKEN`, or run `twi chat --mock`.

Twitch IRC connection status is connection-level: Multi-channel live mode joins each configured channel, but Twitch IRC connect, reconnect, and disconnect callbacks are not independent per-channel events.

Avatars, badges, emotes, and emoji look like text: this is expected and is the only rendering mode. `twi` has no terminal-image rendering path, so authors always show a `[XY]` initials chip (or nothing when `avatar_mode = "off"`), badges show compact labels, Twitch emotes show their matched text token, and standard emoji show the native Unicode glyph.

## Automation and durable history

Producer, consumer, foreground recorder, and local history commands are implemented
through UI-independent services and explicit public DTOs. See [Automation](automation.md) for
capabilities, examples, coverage/cursor guarantees, retention, and validation limits.
Live Twitch observation parity requires controlled credentialed validation.
