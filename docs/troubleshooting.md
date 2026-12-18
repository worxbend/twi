# Troubleshooting

This guide focuses on practical failure modes. Run `twi doctor` first; it is designed to report setup problems without printing secrets.

## Missing Credentials

If live chat reports missing credentials, choose one credential source:

```sh
export TWITCH_USERNAME="your_twitch_login"
export TWITCH_ACCESS_TOKEN="<oauth token from Twitch>"
go run ./cmd/twi chat --channel somechannel
```

On supported Unix platforms, prefer `twi login` for saved OAuth credentials:

```sh
export TWITCH_CLIENT_ID="your_client_id"
export TWITCH_CLIENT_SECRET="<client secret from Twitch>"
go run ./cmd/twi login
```

Flat config and environment values take precedence over saved credentials. If old env vars are still set, saved login results may not appear to take effect.

## Invalid Or Missing Scopes

Live IRC needs `chat:read` to read chat and `chat:edit` to send chat. `twi chat` validates token identity, expiry, and scopes before IRC startup when Twitch OAuth validation is reachable. Definitive invalid states stop startup with redacted guidance. Transient validation failures warn and let IRC authentication decide.

### `OAuth token belongs to Twitch user "...", not configured username "..."`

Seen on `twi` before 0.12.0. `twitch_username` is not the channel you join — it is the IRC login, and Twitch requires it to be the account the token was issued to. Since 0.12.0 twi derives that login from the token, so this is a warning rather than a failure and the connection proceeds as the token's own account.

To silence the warning, remove `twitch_username` from your config (recommended — it is derived) or set it to the account the token belongs to. `twi doctor` names that account. The channels you join are unaffected either way: any account can read and send in any channel it is not banned from.

## Login Does Not Open Or Save

`twi login` uses a local callback URL by default:

```text
http://localhost:1337/api/connect/twitch/callback
```

Register that redirect URI on the Twitch app. On non-Unix builds, saved credentials are unsupported and login stops before opening the browser. Use environment variables or a private flat config file if you manually build for an unsupported platform.

## Avatars, Badges, Emotes, And Emoji Render As Text

This is expected and is the only supported rendering mode: `twi` has no
terminal-image rendering path. Avatars always show as an `[XY]` initials chip
derived from the author's display name (or nothing when `avatar_mode =
"off"`), badges as compact labels such as `[mod]`/`[sub]`/`[vip]`, Twitch
emotes as their matched text token, and standard emoji as the native Unicode
glyph.

Use:

```sh
go run ./cmd/twi doctor
```

Look for `avatar=` on the `feature modes` line, for example
`[ok] feature modes: avatar=initials animation=fast ...`; `off` and
`initials` are the only accepted values, and the line ends with
`unknown: avatar=...` when the config holds another one.

## Docker Cannot Reach Twitch Credentials

Pass credentials at runtime. Do not bake them into the image:

```sh
docker run --rm -it \
  -e TWITCH_USERNAME \
  -e TWITCH_ACCESS_TOKEN \
  twi:local chat --channel somechannel
```

If Docker itself fails before the container starts, check daemon access. Podman-equivalent checks are useful locally but do not replace exact Docker release evidence.

## Debug Logs

Enable debug logs only when you need diagnostics:

```sh
twi chat --channel somechannel --debug-log
twi doctor --debug-log
```

Logs redact known credential values, but they can still include usernames, channel names, hostnames, non-secret IDs, timing, and terminal details. Review debug logs before sharing them.

## Credential File Permission Errors

On Unix, the credential directory must be `0700` or stricter and the credential file must be `0600` or stricter. Any permission bit beyond those (a group or other bit, or owner execute on the file), any set-user-ID, set-group-ID or sticky bit, and a symlink or non-regular file at either path are rejected. The error names the path and the `chmod` that fixes it.

A too-open directory blocks every credential operation; run the hinted `chmod 700`. GNU `chmod 700` keeps a directory's set-group-ID bit (for example, one inherited from a setgid parent), so if the error persists, run `chmod g-s DIR` or `chmod 00700 DIR`. A too-open file blocks loading only: run the hinted `chmod 600`, or run `twi login` again, which replaces the file with a new `0600` one. A symlink at either path is never followed or replaced; move it aside before running `twi login` again.

## Mock Mode Works But Live Mode Fails

Mock mode does not use Twitch credentials, network clients, or terminal image support. If mock mode works but live mode fails, check credentials, scopes, Twitch reachability, and local network access with `twi doctor`.

## Automation and durable history

Producer, consumer, foreground recorder, and local history commands are implemented
through UI-independent services and explicit public DTOs. See [Automation](automation.md) for
capabilities, examples, coverage/cursor guarantees, retention, and validation limits.
Live Twitch observation parity requires controlled credentialed validation.
