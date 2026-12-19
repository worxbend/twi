# CLI reference

<!-- Generated from each command's --help by TestCLIReference in
internal/cli/clidoc_test.go. Do not edit; run
go test ./internal/cli -run TestCLIReference -update -->

This page lists every `twi` command and flag, generated from the
flag definitions, so it always matches the binary. Exit codes, output records
and examples are in [automation.md](automation.md); configuration keys and
environment variables are in [config.md](config.md). `twi --help`
and `twi COMMAND --help` print the same text.

Flags take one or two leading dashes: `-channel` and `--channel` are the same flag.

- [twi chat](#twi-chat)
- [twi produce](#twi-produce)
- [twi consume](#twi-consume)
- [twi record](#twi-record)
- [twi history](#twi-history)
- [twi history status](#twi-history-status)
- [twi history prune](#twi-history-prune)
- [twi history upgrade](#twi-history-upgrade)
- [twi history search](#twi-history-search)
- [twi history sessions](#twi-history-sessions)
- [twi history backup](#twi-history-backup)
- [twi version](#twi-version)
- [twi completion](#twi-completion)
- [twi account](#twi-account)
- [twi config](#twi-config)
- [twi config show](#twi-config-show)
- [twi config path](#twi-config-path)
- [twi doctor](#twi-doctor)
- [twi login](#twi-login)
- [twi logout](#twi-logout)
- [twi profile](#twi-profile)
- [twi profile list](#twi-profile-list)
- [twi profile show](#twi-profile-show)
- [twi profile set](#twi-profile-set)
- [twi setup](#twi-setup)

## twi chat

```text
twi chat [--channel name] [--channels a,b] [--mock] [--debug-log]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | credential account name; never falls back to the default account |
| `--allow-send` |  |  | enable separately authenticated acknowledged Helix sends |
| `--channel` | login |  | Twitch channel login to join; repeat for multiple channels |
| `--channels` | logins |  | comma-separated Twitch channel logins to join (adds to --channel) |
| `--config` | path |  | config file path |
| `--debug-log` |  |  | enable redacted structured debug logging |
| `--debug-log-path` | path |  | debug log file path; defaults to debug.log in the twi cache directory |
| `--history` | path |  | attach read-only to the history database at path; does not start a recorder |
| `--mock` |  |  | run against the built-in mock chat source |
| `--no-record-history` |  |  | disable automatic history recording configured by record_history or TWI_RECORD_HISTORY for this run |
| `--record-history` | path |  | record observed TUI chat to the private history database at path |
| `--transport` | string | `irc` | live reader transport: irc or eventsub |

## twi produce

Alias: `twi -P`

```text
twi produce (-P) --channel name [--message TEXT | --file PATH] [--dry-run]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | credential account name; never falls back to the default account |
| `--action` |  |  | send lines as IRC /me actions; requires --transport irc |
| `--auth` | string | `user` | authorization: user token, or app token with --sender over Helix |
| `--broadcast` |  |  | send every line record to each selected channel; needed for more than one |
| `--channel`, `-t` | login |  | channel login, # optional; repeatable, duplicates dropped |
| `--channels` | logins |  | comma-separated channel logins; adds to --channel |
| `--config` | path |  | config file path |
| `--connect-timeout` | duration | `30s` | time allowed to connect and join every channel before exit 4; not the command lifetime |
| `--delimiter` | string | `newline` | line record delimiter: newline or nul; lines input only |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--dry-run` |  |  | validate and route only: no credentials, no sends, validated receipts |
| `--duration` | duration |  | deadline for the whole batch, rate waits and input reads included |
| `--file` | path |  | input file path, - for stdin once; repeatable, read in order |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--input-format` | string | `lines` | lines, one message per line, or jsonl, one producer-input-v1 record per line |
| `-J` |  |  | same as --format jsonl; conflicts with --format text |
| `--message`, `-m` | text |  | message text; repeatable, sent in order, all validated first; excludes --file |
| `--min-interval` | duration |  | extra wait between sends to one channel; cannot relax Twitch limits |
| `--on-error` | string | `stop` | after a failed record: stop, or continue with the next; a mixed batch exits 8 |
| `--quiet`, `-q` |  |  | suppress informational diagnostics, never records or errors |
| `--rate-limit` | string | `wait` | wait for a send permit, or fail to refuse the record locally (exit 5) |
| `--reply-to` | id |  | reply parent message id; not with jsonl input or more than one channel |
| `--request-timeout` | duration | `15s` | timeout for each Twitch API call and chat send; an expired send is unknown (exit 4) |
| `--sender` | login |  | app-token sender login; required by --auth app |
| `--shared-chat` | string |  | app-token delivery: source or all; --auth app sends source when unset |
| `--skip-empty` |  |  | skip empty records instead of failing them as invalid input |
| `--transport` | string | `helix` | send transport: helix (acknowledged) or irc (explicit, unconfirmed) |

## twi consume

Alias: `twi -C`

```text
twi consume (-C) --channel name [--last N | --since TIME] [--follow]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | credential account name; never falls back to the default account |
| `--after` | cursor |  | start after this opaque history cursor; excludes --cursor-file |
| `--allow-partial` |  |  | accept known capture gaps with stderr warnings instead of exit 6 |
| `--channel`, `-t` | login |  | channel login, # optional; repeatable, duplicates dropped |
| `--channels` | logins |  | comma-separated channel logins; adds to --channel |
| `--config` | path |  | config file path |
| `--connect-timeout` | duration | `30s` | time allowed to connect and join every channel before exit 4; not the command lifetime |
| `--count`, `-c` | N |  | stop after N emitted records in total, not per channel |
| `--cursor-file` | path |  | resume from and checkpoint to this path; first use needs a start selector |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--duration` | duration |  | maximum command lifetime, not a history lookback |
| `--events` | string | `messages` | messages, or all to add notice, user_notice and moderation records |
| `--exit`, `-e` |  |  | exit at the end of the history snapshot, the default for a history read |
| `--follow`, `-f` |  |  | keep reading recorded messages after the history snapshot |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |
| `--idle-timeout` | duration |  | stop after this long without an emitted record; keepalives do not count |
| `-J` |  |  | same as --format jsonl; conflicts with --format text |
| `--last` | N |  | last N messages per channel, as --offset -N |
| `--offset`, `-o` | position |  | history start position: beginning, end, or -N for the last N messages per channel |
| `--quiet`, `-q` |  |  | suppress informational diagnostics, never records or errors |
| `--since` | time |  | inclusive start time: RFC3339, now, or a duration before now such as 10m |
| `--source` | string | `auto` | auto (history with a history selector, else live), live, or history |
| `--text-only` |  |  | print message bodies only; needs --format text and --events messages |
| `--time-field` | string | `event` | timestamp --since and --until compare: event or received |
| `--transport` | string | `irc` | live reader transport: irc or eventsub |
| `--until` | time |  | exclusive end time, as --since; needs --since or --offset beginning |

## twi record

```text
twi record --channel name [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | credential account name; never falls back to the default account |
| `--channel`, `-t` | login |  | channel login, # optional; repeatable, duplicates dropped |
| `--channels` | logins |  | comma-separated channel logins; adds to --channel |
| `--config` | path |  | config file path |
| `--connect-timeout` | duration | `30s` | time allowed to connect and join every channel before exit 4; not the command lifetime |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |
| `-J` |  |  | same as --format jsonl; conflicts with --format text |
| `--max-bytes` | size | `1GiB` | target store size including the WAL, such as 512MiB |
| `--quiet`, `-q` |  |  | suppress informational diagnostics, never records or errors |
| `--retention` | duration | `168h0m0s` | delete records older than this age while recording |
| `--transport` | string | `irc` | live reader transport: irc or eventsub |

## twi history

```text
twi history status|prune|search|upgrade|sessions|backup [--history PATH]
```

## twi history status

```text
twi history status [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |

## twi history prune

```text
twi history prune [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--dry-run` |  |  | report what pruning would delete, without deleting or upgrading |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |
| `--max-bytes` | size | `1GiB` | target store size including the WAL, such as 512MiB |
| `--retention` | duration | `168h0m0s` | delete records older than this age |

## twi history upgrade

```text
twi history upgrade [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |

## twi history search

```text
twi history search --query TEXT [--prefix] [--channel name] [--author login] [--since TIME] [--until TIME] [--order newest|relevance] [--limit N] [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--author` | login |  | only messages from this author login, @ optional |
| `--channel`, `-t` | login |  | channel login, # optional; repeatable, duplicates dropped |
| `--channels` | logins |  | comma-separated channel logins; adds to --channel |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |
| `-J` |  |  | same as --format jsonl; conflicts with --format text |
| `--limit` | N | `100` | maximum results N, 1 to 1000 |
| `--order` | string | `newest` | result order: newest or relevance |
| `--prefix` |  |  | match the quoted phrase as a prefix (phrase followed by *) |
| `--query` | text |  | literal phrase text to find in captured message bodies |
| `--since` | time |  | inclusive received start time: RFC3339, now, or a duration before now |
| `--until` | time |  | exclusive received end time: RFC3339, now, or a duration before now |

## twi history sessions

```text
twi history sessions [--channel name] [--since TIME] [--limit N] [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--channel`, `-t` | login |  | channel login, # optional; repeatable, duplicates dropped |
| `--channels` | logins |  | comma-separated channel logins; adds to --channel |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |
| `--limit` | N | `100` | maximum sessions N, newest first, 1 to 1000 |
| `--since` | time |  | only sessions capturing at or after this time: RFC3339, now, or a duration before now |

## twi history backup

```text
twi history backup --to PATH [--history PATH]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--diagnostic-format` | string | `text` | stderr diagnostic format: text or jsonl |
| `--format` | string | `jsonl` | stdout format: jsonl or text, whatever the terminal |
| `--history` | path |  | history database path; defaults to history.sqlite3 in $XDG_STATE_HOME/twi or ~/.local/state/twi |
| `--to` | path |  | new private backup file path; must not exist |

## twi version

```text
twi version
```

## twi completion

```text
twi completion bash|zsh|fish
```

## twi account

```text
twi account list | show NAME | remove NAME
```

```text
Save credentials with: twi login --account NAME
remove NAME is twi logout --account NAME: it revokes the token at Twitch, then deletes it
```

## twi config

```text
twi config show|path
```

## twi config show

```text
twi config show [--config path]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--config` | path |  | config file path |

## twi config path

```text
twi config path [--config path]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--config` | path |  | config file path |

## twi doctor

```text
twi doctor
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | check the credential account name instead of the default one |
| `--config` | path |  | config file path |
| `--debug-log` |  |  | enable redacted structured debug logging |
| `--debug-log-path` | path |  | debug log file path; defaults to debug.log in the twi cache directory |

## twi login

```text
twi login [--config path] [--account NAME] [--capability NAME] [--device]
          [--redirect-uri url] [--timeout duration] [--dry-run] [--write-default-config]
```

```text
Starts Twitch OAuth login. The default capability, tui, requests:
  chat:read                    read Twitch IRC chat
  chat:edit                    send Twitch IRC chat
  channel:manage:broadcast     view/edit your stream's title, category,
                                language, and tags (Stream Info tab), and
                                create/list stream markers (Misc tab)
  moderator:read:followers     show your follower count in the status line
  channel:read:subscriptions   show your subscriber count in the status line
  clips:edit                   create clips of your active stream (/clip)
  user:read:follows            build the /channels picker from channels you follow

Any other --capability requests only the scopes of that one job (see
docs/auth.md); --dry-run prints the scopes a login would request.

Required for authorization-code login:
  TWI_TWITCH_CLIENT_ID or TWITCH_CLIENT_ID
  TWI_TWITCH_CLIENT_SECRET or TWITCH_CLIENT_SECRET

Behavior:
  twi opens a browser, listens for the localhost OAuth callback, validates the
  returned token with Twitch, and prints only identity/scope status. Access
  tokens, refresh tokens, callback codes, OAuth state, authorization URLs, and
  client secrets are not printed. Successful logins save tokens through the
  private credential store on supported Unix platforms. Non-Unix builds keep
  saved credentials disabled, so use environment variables or a private flat
  config file there. Environment variables and flat config credentials still
  take precedence when present.

  --device uses Twitch's device grant flow and displays the activation URL and
  user code for consent in another browser. It does not open a local browser or
  listen for a callback. The private device code and tokens are never printed.
  Device login requires a client ID; confidential clients use their configured
  client secret. An explicitly selected --account never falls back to another
  account's environment credentials.

  The redirect URI defaults to --redirect-uri's flag default unless
  twitch_redirect_url (or TWI_TWITCH_REDIRECT_URL / TWITCH_REDIRECT_URL) is
  set in config, in which case that value is used instead; an explicit
  --redirect-uri flag always wins over both. --write-default-config writes a
  starter config.toml (with no secrets) at the effective config path first,
  but only if that file does not already exist, and never during --dry-run.
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | save credentials to the account name instead of the default one |
| `--capability` | name | `tui` | authorization capability name: tui, chat-read, chat-send, bot-send, channel-bot, eventsub-read, moderation-read, validation |
| `--config` | path |  | config file path |
| `--debug-log` |  |  | enable redacted structured debug logging |
| `--debug-log-path` | path |  | debug log file path; defaults to debug.log in the twi cache directory |
| `--device` |  |  | authorize on another browser using Twitch's device code flow; no localhost callback |
| `--dry-run` |  |  | explain login requirements without opening a browser, listening for a callback, or contacting Twitch |
| `--redirect-uri` | url | `http://localhost:1337/api/connect/twitch/callback` | localhost OAuth callback url registered for the Twitch app |
| `--timeout` | duration | `5m0s` | maximum time to wait for browser authorization and callback |
| `--write-default-config` |  |  | write a starter config.toml at the effective config path first, only if it does not already exist (skipped during --dry-run) |

## twi logout

```text
twi logout [--account NAME] [--local-only] [--config path]
```

```text
Revokes the saved Twitch token at Twitch, then deletes the saved credentials
of the default account, or of --account NAME. An expired access token says
nothing about the refresh token, so twi then redeems the refresh token once
(with the configured client secret, if any) and revokes the fresh token.

If Twitch cannot be reached or refuses, the saved credentials are still
deleted, twi exits 4, and a warning says the token stays usable until it
expires or you disconnect the app at
https://www.twitch.tv/settings/connections.
Saved credentials that cannot be read are deleted the same way.

--local-only deletes without reading the config or contacting Twitch. Tokens
set in the environment or in config.toml are not touched. No token is ever
printed.

Exit status: 0 revoked (or already invalid, or nothing saved) and deleted;
4 deleted, but the revocation was not confirmed; 7 the credential store could
not be opened, locked or deleted from; 1 the config cannot be loaded; 2 usage.
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--account` | name |  | sign out the account name instead of the default one |
| `--config` | path |  | config file path |
| `--local-only` |  |  | delete the saved credentials without revoking them at Twitch |

## twi profile

```text
twi profile list|show|set <name>
```

## twi profile list

```text
twi profile list [--config path]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--config` | path |  | config file path |

## twi profile show

```text
twi profile show [--config path]
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--config` | path |  | config file path |

## twi profile set

```text
twi profile set <name> [--config path] [--background '#rrggbb' --foreground '#rrggbb' --accent '#rrggbb' --muted '#rrggbb' --border '#rrggbb' --surface '#rrggbb' --warning '#rrggbb' --error '#rrggbb' --success '#rrggbb']
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--accent` | string |  | custom theme accent hex |
| `--background` | string |  | custom theme background hex (only used with the 'custom' profile) |
| `--border` | string |  | custom theme border hex |
| `--config` | path |  | config file path |
| `--error` | string |  | custom theme error hex |
| `--foreground` | string |  | custom theme foreground hex |
| `--muted` | string |  | custom theme muted hex |
| `--success` | string |  | custom theme success hex |
| `--surface` | string |  | custom theme surface hex |
| `--warning` | string |  | custom theme warning hex |

## twi setup

```text
twi setup [--config path] [--non-interactive] [--username login] [--client-id id] [--channel name]...
          [--enable-mouse[=bool]] [--avatar-mode mode] [--animation-mode mode]
          [--login | --login-dry-run]
```

```text
Creates or updates the flat config file. Setup sets the username, client ID,
default channels, mouse mode, avatar mode, and animation mode from its flags
or prompts, then writes every non-secret persisted setting of the effective
config, environment overrides included, as login --write-default-config does.

Setup does not ask for or write OAuth tokens, refresh tokens, callback codes,
OAuth state, authorization URLs, or client secrets. Use the login handoff to
save tokens through the private credential store on supported Unix platforms.
```

| Flag | Value | Default | Description |
| --- | --- | --- | --- |
| `--animation-mode` | mode |  | animation mode: off, reduced, or fast |
| `--avatar-mode` | mode |  | avatar mode: off or initials |
| `--channel` | login |  | default Twitch channel login; repeat for multiple channels |
| `--channels` | logins |  | comma-separated default Twitch channel logins (adds to --channel) |
| `--client-id` | id |  | Twitch app client id to write as twitch_client_id |
| `--config` | path |  | config file path |
| `--enable-mouse` |  |  | enable terminal mouse support |
| `--login` |  |  | run twi login after writing non-secret config |
| `--login-dry-run` |  |  | run twi login --dry-run after writing non-secret config |
| `--non-interactive` |  |  | write config from flags and current defaults without prompts |
| `--username` | login |  | Twitch login to write as twitch_username |
