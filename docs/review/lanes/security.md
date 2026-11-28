# Lane: security

Verifier pass over the security-lane reviewer output. Every location below was opened at commit `b7702a9` (branch `main`). Each finding was checked against the code. Wrong line numbers, counts and claims were fixed. Unverified items are marked **needs-check**.

## Summary

Scope: `internal/auth`, `internal/storage`, `internal/config`, `internal/runtimeauth`, `internal/debuglog`, `internal/textsafe`, `internal/doctor`, `internal/history` (SQL and file policy), `internal/sendquota` (account lock), `internal/cli` (login, login_device, setup, accounts, debug, runtime_auth, credential_holder, the credential parts of cli.go) and `.github/workflows/*`.

No critical issues. The basics hold up:
- All user values in SQL are bound parameters.
- The credential file uses `O_NOFOLLOW`, fstat re-validation, atomic temp+rename, exact 0600/0700 modes and redacted errors.
- `auth.Secret` redacts under fmt and JSON.
- The device flow strictly validates the verification URL (`internal/auth/device.go:117-137`).
- OAuth state is 32 random bytes, compared in constant time (`internal/auth/oauth.go:371`).
- Account names are allowlisted (`internal/storage/accounts.go:12-24`).
- Workflow actions are SHA-pinned.

The main problems are structural. They match this review's focus on DDD and code smells.

1. **No single credential model.** The same token triple is carried by five types. Three of them use plain `string` for secrets: `config.TwitchConfig`, `twitch.TokenCredentials`, `irc.OAuthRefresh`; only `storage.CredentialRecord` and `auth.TokenSet` use `auth.Secret`. Every hop is converted and `Reveal()`ed by hand (SEC-001).
2. **The OAuth token endpoint is implemented four times**: auth-code exchange, device poll, `runtimeauth` refresh and the IRC built-in refresh. The IRC built-in refresh is unreachable in production, because both `irc.Config` builders set `RefreshOAuth`. `RefreshAvailable()` hard-requires a client secret, which blocks refresh for public (device-flow) clients (SEC-002).
3. **Credential use cases live in the CLI adapter.** `cli.go` (1394 lines) and `cli/runtime_auth.go` contain two refresh-persist paths that diverge. The `runtimeauth` path leaves `ExpiresAt`/`UpdatedAt`/`Scopes` stale. A new `runtimeauth.Manager` is built on every IRC reconnect (SEC-012).
4. **The private-filesystem rule is re-implemented in storage, history, sendquota and cli/debug, and the copies contradict each other.** The ancestor-symlink walk in `sendquota.WithAccountLock` sits on the token-refresh path. On a host whose `$HOME`/`XDG_STATE_HOME` path has a symlinked ancestor, refresh therefore fails (SEC-007).
5. **God files:** `storage/credentials.go` (912 lines, 7 responsibilities plus test fakes), `cli/login.go` (602 lines) and `doctor/doctor.go` (664 lines). Doctor claims it is read-only and free of UI imports, but it creates directories and transitively imports `bubbletea` and `lipgloss`.

Behavioural security gaps confirmed:
- `config.toml` may hold tokens or the client secret, but it is loaded with no mode check (SEC-004).
- The debug logger's secret set is frozen when it opens, so rotated tokens are never registered (SEC-005).
- Delete and re-save refuse a credential file with too-open modes, which leaves the token on disk (SEC-006).
- There is no logout for the default store and no Twitch token revocation anywhere (SEC-027, new).
- The login browser is launched with `exec.CommandContext` bound to the login context, so the browser process gets SIGKILL when login returns (SEC-028, new).
- `release.yml` grants `contents: write` to the whole build job and restores a shared Go cache. `pages.yml` grants `pages`/`id-token` at workflow level (SEC-009).
- The localhost callback accepts the first request whatever its state (SEC-008, downgraded to low).

PLAN status:
- **A6** (shared refresh manager) is partly done. `runtimeauth` exists, but `credentialHolder.applyRefresh` still consumes `irc.OAuthRefresh`, the IRC built-in refresh still exists, and managers are per connection.
- **A12** is open. `config` still imports `theme`, `twitch` and `auth`.
- **A18** is partly done. There is no permission check or test for `config.toml`, and EventSub ingest is not sanitized.
- **A21** is mostly done. SHA pins, CycloneDX SBOMs and unsigned SLSA provenance (`scripts/release-metadata.py`) are published. Signing/attestation is missing.

Gates: `go vet` and `staticcheck` were clean on these packages, per the reviewer. The verifier did not re-run the full gates and only used `go list -deps`.

Suggested execution order: SEC-009, SEC-005, SEC-006, SEC-004, SEC-028, SEC-027 (small, independent security fixes). Then SEC-007, SEC-003, SEC-015 (storage restructure). Then SEC-001, SEC-002, SEC-012, SEC-011 (credential bounded context). Then the rest.

## Findings

### SEC-001 — Credential domain has five parallel DTOs; secrets are plain strings in three of them

- **Severity:** high
- **Category:** ddd
- **Effort:** L
- **Locations:** `internal/config/config.go:41-48`, `internal/twitch/token_validation.go:29-43`, `internal/storage/credentials.go:59-103`, `internal/auth/login.go:105-111`, `internal/cli/credential_holder.go:22-58`, `internal/cli/runtime_auth.go:17-84`, `internal/cli/cli.go:1163-1180`, `internal/cli/live_data.go:41`, `internal/cli/producer_bootstrap.go:31`
- **Evidence:**
  - `config.TwitchConfig{Username, OAuthToken, RefreshToken, ClientID, ClientSecret, RedirectURL string}`.
  - `twitch.TokenCredentials{Username, OAuthToken, RefreshToken, ClientID, ClientSecret string}`.
  - `storage.CredentialRecord{AccessToken, RefreshToken auth.Secret ...}` and `auth.TokenSet{AccessToken, RefreshToken Secret ...}`.
  - `irc.OAuthRefresh{AccessToken, RefreshToken auth.Secret ...}` is the IRC transport's own refresh DTO, and `credentialHolder.applyRefresh` (credential_holder.go:46-58) reveals it back into `config.TwitchConfig`.
  - Hand-written conversions:
    - `runtime_auth.go:29` builds `TokenCredentials` from a `CredentialRecord`.
    - `runtime_auth.go:48`, `live_data.go:41` and `producer_bootstrap.go:31` each repeat the same 5-field literal from `TwitchConfig`.
    - `runtime_auth.go:53,74` and `live_data.go:77` build `irc.OAuthRefresh` from `TokenCredentials`.
    - `cli.go:1163 applyCredentialRecord` copies `CredentialRecord` into `TwitchConfig` via `Reveal()`.
- **Problem:** The ubiquitous-language concept "Twitch credential" has no owner. A `%+v` of `config.Config`, `twitch.TokenCredentials` or `runtimeauth.Config` prints raw tokens. This is primitive obsession on secrets, plus shotgun surgery: refresh, persist and precedence rules are spread across cli, config, twitch, irc and runtimeauth. It blocks PLAN A6.
- **Recommendation:**
  1. Pin first: `internal/auth/credential_test.go`, asserting that `fmt.Sprintf("%+v", c)`, `fmt.Sprintf("%#v", c)` and `json.Marshal(c)` of the new type contain neither the access nor the refresh token.
  2. Add `internal/auth/credential.go`:
     ```go
     type ClientApp struct { ID string; Secret Secret }
     type Credential struct {
         Login, UserID string
         Client        ClientApp
         Access, Refresh Secret
         TokenType     string
         Scopes        []Scope
         ExpiresAt     time.Time
     }
     func (c Credential) Redactor() Redactor
     func (c Credential) CanRefresh() bool // see SEC-002 for the rule
     ```
  3. Change `twitch.TokenCredentials` to embed or alias `auth.Credential`, or change its `OAuthToken`, `RefreshToken` and `ClientSecret` fields to `auth.Secret`. `twitch` already imports `auth` (verify with `go list -deps ./internal/twitch | grep internal/auth`). Call `Reveal()` only in transport adapters: `helix` request building, `irc` PASS, and the token endpoint.
  4. Change the `config.TwitchConfig` secret fields to `auth.Secret`. In `internal/config/settings.go:54-73` the `apply` funcs wrap with `auth.NewSecret(v)`, and the `display` funcs keep `redact(...)`.
  5. Replace `irc.OAuthRefresh` with `auth.Credential` (or a small `auth.Rotation{Access, Refresh Secret; TokenType string; Scopes []Scope; ExpiresAt, RefreshedAt time.Time}`). `credentialHolder` then holds an `auth.Credential`.
  6. Add `storage.CredentialRecord.ToAuth() auth.Credential` and `storage.FromAuth(auth.Credential, displayName string, updatedAt time.Time) CredentialRecord`. Delete `applyCredentialRecord` (cli.go:1163) and the 5-field literals at `runtime_auth.go:29,48`, `live_data.go:41` and `producer_bootstrap.go:31`. Replace them with one helper `credentialsFromConfig(config.TwitchConfig) auth.Credential` (temporary, until SEC-012 moves it).
  7. Order: 2 → 3 → 4 → 5 → 6. Each step compiles on its own. Run `go test ./internal/... && go vet ./...` after each.
- **Target:** `internal/auth/credential.go`; `internal/twitch/token_validation.go`; `internal/config/config.go`; `internal/storage/credential_record.go`
- **Depends on:** —
- **Skills:** security-and-hardening, clean-code-guard, code-perfection
- **Initial-review ref:** PLAN.md §9 Authentication seam; §10 A6

### SEC-002 — Four OAuth token-endpoint clients with drifting limits, redirect policy and client-secret rules; public-client refresh blocked

- **Severity:** high
- **Category:** duplication
- **Effort:** L
- **Locations:** `internal/auth/oauth.go:396-447`, `internal/auth/device.go:62-85`, `internal/auth/device.go:146-204`, `internal/runtimeauth/manager.go:129-182`, `internal/twitch/irc/client.go:837-919`, `internal/twitch/irc/client.go:500`, `internal/twitch/token_validation.go:37-43`, `internal/cli/cli.go:1117-1127`, `internal/doctor/doctor.go:527-538`
- **Evidence:**
  - Body caps differ:
    - `auth` uses `maxOAuthResponseBodySize = 4096` (oauth.go:33).
    - `runtimeauth` uses `jsonbody.Decode(resp.Body, 64*1024, ...)` (manager.go:166).
    - `irc` uses `maxOAuthRefreshBodySize = 4096` (irc/limits.go:7).
  - Redirect policy differs. Only `device.go:71` sets `CheckRedirect = ErrUseLastResponse`. `oauth.go:411`, `manager.go:151` and `irc/client.go:878` follow redirects. On a 307/308, Go replays the form body (refresh_token + client_secret) to the redirect target.
  - Timeouts: `oauth.go:85` falls back to `http.DefaultClient`. That is bounded by a context timeout (`oauth.go:172`, `device.go:63`), so the reviewer's "no timeout" claim is wrong. `runtimeauth` and `irc` use a 15s `http.Client.Timeout`.
  - Client secret: `device.go:153-155` sends `client_secret` only when present, so a public client works. `manager.go:145` and `irc/client.go:869` always send `client_secret=` even when it is empty.
  - `TokenCredentials.RefreshAvailable()` (token_validation.go:39-43) requires `ClientSecret != ""`. It gates `runtimeauth.refreshLocked` (manager.go:131), `Manager.Validate` (manager.go:71) and the IRC refresh trigger (`irc/client.go:500` via `oauthRefreshConfig.available()` at 837-843), even when a delegate `RefreshOAuth` is set.
  - The IRC built-in refresh (`irc/client.go:845-919`) is unreachable in production. Both `irc.Config` builders set `RefreshOAuth` (`internal/cli/cli.go:103`, `internal/cli/live_data.go:72`), and `refresh()` returns early at 846-848.
  - `cli.refreshCapabilityWarning` (cli.go:1117-1127) and `doctor.clientSecretCheck` (doctor.go:527-538) tell device-flow users to set a secret they may not have.
- **Problem:** Security-sensitive protocol knowledge is copied four times and has drifted: grant types, size caps, redirect policy, error mapping and secret handling. A device-flow login, which works without a secret, produces a refresh token that twi refuses to redeem. That ends sessions after about 4 hours. **needs-check:** confirm against current Twitch docs that public-client `refresh_token` grants omit `client_secret`.
- **Recommendation:**
  1. Pin first: table tests in `internal/auth/tokenendpoint_test.go` using `httptest.Server`, one per grant (`authorization_code`, `urn:ietf:params:oauth:grant-type:device_code`, `refresh_token`). Assert:
     - the form fields;
     - `client_secret` is absent when the secret is empty;
     - a 4097-byte body is rejected;
     - a 307 to another host is not followed;
     - a stalled server times out.
  2. Create `internal/auth/tokenendpoint.go`:
     ```go
     type TokenEndpoint struct { URL string; Client *http.Client; Timeout time.Duration; Now func() time.Time }
     func (e TokenEndpoint) ExchangeCode(ctx context.Context, app ClientApp, code Secret, redirectURI string) (TokenSet, error)
     func (e TokenEndpoint) PollDevice(ctx context.Context, app ClientApp, deviceCode Secret, scopes []Scope) (TokenSet, DevicePollStatus, error)
     func (e TokenEndpoint) Refresh(ctx context.Context, app ClientApp, refresh Secret) (TokenSet, error)
     func (e TokenEndpoint) post(ctx context.Context, form url.Values) (int, []byte, error) // ErrUseLastResponse, LimitReader(4096+1), context timeout
     ```
     Set `client_secret` only when `app.Secret.Present()`.
  3. Make these delegate to it: `TwitchOAuthLoginFlow.exchangeCode` (oauth.go:396), `TwitchDeviceLogin.post/WaitDevice` (device.go:62,146) and `runtimeauth.Manager.refreshLocked` (manager.go:145-173). `refreshLocked` must also keep `expires_in`, `scope` and `token_type`, which it currently discards (manager.go:162-165). SEC-012 needs them to persist `ExpiresAt`.
  4. Delete the dead IRC built-in refresh now: `oauthRefreshResponse` and the HTTP body of `oauthRefreshConfig.refresh` (`irc/client.go:829-835,849-919`), plus the `TokenURL`/`HTTPClient` fields. Make `RefreshOAuth` mandatory whenever refresh is wanted, and change `available()` to `c.RefreshOAuth != nil`. Remove `defaultOAuthTokenURL`, `oauthRefreshTimeout` and `maxOAuthRefreshBodySize` if they become unused. Update `irc` tests that exercise the built-in path to inject `RefreshOAuth`.
  5. Replace the refresh precondition with `auth.Credential.CanRefresh()` = refresh token present && client ID present. Do not require a secret. If confidential-only behaviour must be kept for some path, model it explicitly as `ClientApp.Kind` (`Public`/`Confidential`).
  6. Update `doctor.clientSecretCheck` and `cli.refreshCapabilityWarning` to warn only when the token endpoint actually rejected a secretless refresh, or drop the warning. Fix their comments (cli.go:1108-1116, doctor.go:519-526).
  7. Verify: `go test ./internal/auth/... ./internal/runtimeauth/... ./internal/twitch/irc/... ./internal/cli/...`.
- **Target:** `internal/auth/tokenendpoint.go`
- **Depends on:** SEC-001
- **Skills:** security-and-hardening, security-best-practices, clean-code-guard, refactoring-guru
- **Initial-review ref:** PLAN.md §10 A6; §9 Authentication seam

### SEC-003 — storage/credentials.go is a 912-line god file with 7 responsibilities plus test fakes

- **Severity:** medium
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/storage/credentials.go:1-912`
- **Evidence:** One file contains:
  - consts/errors (20-45);
  - the `CredentialStore` port and `CredentialRecord` (47-103);
  - `CredentialFilePlan`, `CredentialMigration` and mode validation (105-210);
  - the JSON codec (212-240, 552-627);
  - the `CredentialFileStore` adapter (242-413), including `Path/StoreLabel/StoreLocation` (284-301);
  - the `MemoryCredentialStore`/`FailingCredentialStore` fakes (415-550);
  - filesystem hardening helpers (629-799);
  - the error-sanitising types (801-873);
  - platform policy (875-894);
  - clone helpers (896-912).
- **Problem:** The port, DTO, file adapter, codec, generic private-file primitives and test doubles all change for different reasons, which breaks SRP. The hardening helpers cannot be reused, so history, sendquota and cli/debug re-implement them (SEC-007).
- **Recommendation:** Behaviour-preserving moves, one commit each. Run `go test ./internal/storage/... ./internal/cli/...` after every step.
  1. `internal/storage/credential_record.go`: `CredentialStore`, `CredentialRecord`, `CredentialRecordFromLoginResult`, `Redactor`, `Clone`, `cloneCredentialScopes`.
  2. `internal/storage/credential_file_codec.go`: `MarshalCredentialFile`, `ParseCredentialFile`, `credentialFileRecord`, `credentialFileTwitch`, `credentialFileFromRecord`, `toRecord`, `formatCredentialTime`, `parseCredentialTime`, `maxCredentialFileBytes`.
  3. `internal/storage/credential_file_plan.go`: `CredentialFilePlan`, `DefaultCredentialFilePath`, `NewCredentialFilePlan`, `Validate`, `validateError`, `ValidateCredentialDirectoryMode`, `ValidateCredentialFileMode`, `credentialSpecialModeBits` and the mode consts. Optional YAGNI cleanup: `CredentialMigration`/`CredentialMigrationExplicitOnly` (115-123) is a single-valued enum. It is checked only in `Validate` (172-174) and in `credentials_test.go:155,186,193`, and its comment cites stale task ids T009/T010. Remove the field, the check and those three test lines together, or keep it and fix the comment.
  4. `internal/storage/credential_file_store.go`: `CredentialFileStore`, its constructors and methods, and `checkCredentialFile`.
  5. `internal/storage/credential_errors.go`: `credentialStoreError`, `credentialOperationError`, `credentialMalformedPayloadError`, `sanitizedCredentialMessage`, `credentialErrorMatches` and the `Err*` vars.
  6. Merge `credentialFilePlatform` (875-894) into the existing build-tagged `credentials_nofollow_unix.go`/`_other.go`, renamed to `credential_platform_unix.go`/`credential_platform_other.go`.
  7. After SEC-007 lands, replace `validateCredentialDirectory`, `ensureCredentialDirectory`, `validate*Info`, `writeCredentialFileAtomically`, `validateCredentialTempFile` and `syncCredentialDirectory` with `internal/privatefs` calls.
  8. Move the fakes out (SEC-015).
  9. Done when no file in `internal/storage` exceeds about 300 lines and `go vet ./internal/storage/...` is clean.
- **Target:** `internal/storage/credential_*.go`; `internal/privatefs`; `internal/storage/storagetest`
- **Depends on:** —
- **Skills:** code-perfection, clean-code-guard, refactoring-guru
- **Initial-review ref:** PLAN.md §2 (credentials.go listed as a large file)

### SEC-004 — config.toml may hold tokens and the client secret but is loaded without any permission check

- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `internal/config/config.go:333-370`, `internal/config/settings.go:54-73`, `internal/doctor/doctor.go` (`configPathCheck`)
- **Evidence:**
  - `settings.go:54-73` accepts `twitch_oauth_token`, `twitch_refresh_token` and `twitch_client_secret` from the file. These have no `persisted: true`, so twi never writes them itself, but users may.
  - `applyFile` (config.go:333-370) does a plain `os.Open(path)` with no Stat and no mode check.
  - `grep -rn 'Perm()' internal --include=*.go` (non-test) finds no check in `internal/config` or `internal/doctor`.
  - Files twi writes itself are private: `writeFilePrivate` (config.go:268-292) uses `CreateTemp` (0600) and `MkdirAll(dir, 0o700)`.
  - `Config` (config.go:32-38) has no warnings field.
- **Problem:** A hand-created `config.toml` is typically 0644 (umask default). It silently exposes Twitch tokens and the app client secret to other local users (CWE-732). twi enforces 0600 on its own credential file and debug log, but says nothing here.
- **Recommendation:**
  1. Pin first: a test in `internal/config/config_test.go`. A temp `config.toml` at mode 0644 containing `twitch_client_secret = "x"` makes `Load` return a config whose new `Warnings` contains the path. The same file at 0600 yields no warning.
  2. Add `Warnings []string` to `config.Config`, or return a `LoadResult{Config, Warnings}` if keeping `Config` a pure value type is preferred.
  3. In `applyFile`, after `os.Open`, call `file.Stat()`. Track whether `applyKey` set any of the three secret keys (look up the key's `settings` entry, which has no `persisted` flag and has a `display` that redacts). If a secret key was set and `info.Mode().Perm()&0o077 != 0`, append `"config file <path> holds credentials but is readable by group/other; run: chmod 600 <path>"`, with the path passed through `RedactDisplayValue`. Warn rather than fail, for compatibility.
  4. Have `doctor.configPathCheck` return `StatusWarn` with that text. Print it once to stderr in `runLiveChatSessionContext` and in `runLoginContext`.
  5. After SEC-007, use `privatefs.GroupOrOtherReadable(info)` for the predicate.
- **Target:** `internal/config/config.go`; `internal/doctor/checks_config.go`
- **Depends on:** —
- **Skills:** security-and-hardening, security-best-practices
- **Initial-review ref:** PLAN.md §10 A18

### SEC-005 — Debug logger secret set is frozen at open; refreshed tokens are never registered for redaction

- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `internal/cli/debug.go:45-74`, `internal/debuglog/debuglog.go:30-63`, `internal/cli/credential_holder.go:46-58`, `internal/cli/runtime_auth.go:46-84`, `internal/auth/secret.go:24-27`
- **Evidence:**
  - `openDebugLogger` seeds `Secrets` only from `cfg.Twitch.{OAuthToken, RefreshToken, ClientSecret}` (debug.go:64-71).
  - `Logger` is a value type, and `WithSecrets` returns a modified copy (debuglog.go:56-63).
  - `credentialHolder.applyRefresh` rotates tokens (credential_holder.go:46-58) and has no logger.
  - Only `login.go:276,299,311` call `WithSecrets`.
  - Patterns cover `oauth:x`, `Bearer x` and `key=x`/`key: x` (secret.go:23-27). There is no pattern for the bare token or for the `OAuth <token>` header form (`oauth.go:453`, `Authorization: OAuth ...`).
- **Problem:** After a mid-session refresh, the new access and refresh tokens are not in the explicit secret list. An error string that echoes a bare token is written to the debug log unredacted (CWE-532). Long sessions are exactly the ones that refresh.
- **Recommendation:**
  1. Pin first: a test in `internal/cli` (or `internal/debuglog`) that opens a logger on a buffer, calls `holder.applyRefresh` with a new token, logs an error containing the bare new token, and asserts the token is not in the buffer.
  2. Add `internal/debuglog/secrets.go`: `type SecretSet struct { mu sync.RWMutex; secrets []auth.Secret; redactor auth.Redactor }` with `Add(...auth.Secret)` and `Redact(string) string`. `Logger` holds a `*SecretSet` shared by copies. `WithSecrets` calls `Add` and returns `l`. Document that secrets are now process-shared, which is the intended semantics.
  3. Give `credentialHolder` an `onRotate func(...auth.Secret)` set by `liveIRCConfig`/`sharedIRCRefresh` to `logger.AddSecrets`, and call it inside `applyRefresh`.
  4. Add `oauthHeaderPattern = regexp.MustCompile(`(?i)(\boauth\s+)[^\s"'&?]+`)` to `auth/secret.go`, applied in `Redactor.Redact` after `bearerTokenPattern`. Check that it does not over-match prose such as "OAuth token invalid" (manager.go:97). It will: `OAuth token` → `OAuth [redacted]`. Either restrict the pattern to the header context `Authorization:\s*OAuth\s+`, or require a token-shaped tail of 20+ alphanumeric characters `[a-z0-9]{20,}`. Add both cases to the test.
- **Target:** `internal/debuglog/secrets.go`; `internal/cli/credential_holder.go`; `internal/auth/secret.go`
- **Depends on:** —
- **Skills:** security-and-hardening, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A18

### SEC-006 — Delete and re-save refuse a credential file whose mode is too open, leaving the token on disk

- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `internal/storage/credentials.go:386-413`, `internal/storage/credentials.go:355-384`, `internal/storage/credentials.go:632-647`, `internal/storage/credentials.go:186-206`, `internal/storage/credentials.go:695-715`, `internal/cli/accounts.go:61-66`
- **Evidence:**
  - `DeleteCredentials` calls `checkCredentialFile` → `validateCredentialDirectory` (exact 0700) + `validateCredentialFileInfo` → `ValidateCredentialFileMode` (`mode.Perm() != CredentialFileMode` is an error). Any mode other than exactly 0600 returns `ErrInsecureCredentialPermissions` before `os.Remove` (406).
  - `SaveCredentials` calls `validateCredentialReplacementTarget` (373), which has the same exact check. So `twi login` cannot overwrite a 0644 file either.
  - The exact-match rule also rejects stricter modes (0400 file, 0500 dir).
- **Problem:** The more exposed the file is (for example 0644 after a backup restore), the more it needs deleting or replacing. Yet both remove and re-login fail and leave the exposed secret in place. The user gets no remediation hint.
- **Recommendation:**
  1. Pin first, in `internal/storage/credentials_test.go`:
     - a 0644 credential file inside a 0700 dir is removed by `DeleteCredentials`;
     - a 0644 file is replaced by `SaveCredentials`, with mode 0600 afterwards;
     - a 0400 file loads.
  2. `DeleteCredentials`: keep the `Lstat` "not a symlink, is regular" checks and drop the mode check. `os.Remove` does not follow a final symlink, and removing a too-open file is the safe outcome. Keep the parent-dir symlink check.
  3. `validateCredentialReplacementTarget`: same. Allow replacing a too-open regular file. The rename installs a 0600 file.
  4. Change `ValidateCredentialFileMode`/`ValidateCredentialDirectoryMode` to `mode.Perm() &^ CredentialFileMode != 0` (no bits beyond 0600/0700). Keep the special-bit check.
  5. Wrap mode errors as `fmt.Errorf("%w: %s has mode %s; run: chmod 600 %s", ErrInsecureCredentialPermissions, ...)`, with paths through the existing sanitiser.
- **Target:** `internal/storage/credential_file_store.go`, `internal/storage/credential_file_plan.go` (after SEC-003)
- **Depends on:** —
- **Skills:** security-and-hardening, code-audit
- **Initial-review ref:** new

### SEC-007 — Private-filesystem policy duplicated across four packages with contradictory rules; ancestor-symlink walk sits on the token-refresh path

- **Severity:** medium
- **Category:** duplication
- **Effort:** M
- **Locations:** `internal/storage/credentials.go:649-799`, `internal/storage/filesystem.go:27-49`, `internal/history/files.go:9-58`, `internal/history/lock_unix.go:34-40`, `internal/sendquota/quota.go:224-278`, `internal/sendquota/lock_unix.go:44-47`, `internal/sendquota/quota.go:80,133`, `internal/sendquota/connection.go:39,76`, `internal/sendquota/leases.go:68,239`, `internal/cli/debug.go:76-106`, `internal/cli/debug_open.go:22-53`, `internal/runtimeauth/manager.go:134`
- **Evidence:**
  - `storage` checks only the immediate parent: exact 0700, no owner check (credentials.go:649-693).
  - `history.validateDirectory` (files.go:34-58) and `sendquota.checkAncestors` (quota.go:265-278) walk every ancestor up to `/`, reject any symlink, and check owner + `perm&0077`.
  - `cli/debug` checks `perm&0o077` with no owner check (debug.go:102).
  - `owned(info)` exists twice: `history/lock_unix.go:34-40` and `sendquota/lock_unix.go:44-47`.
  - `sendquota` repeats `!owned(info) || info.Mode().Perm()&0077 != 0` at 7 sites.
  - `runtimeauth.refreshLocked` runs inside `sendquota.WithAccountLock` (manager.go:134), which calls `checkAncestors(dir)` (quota.go:250).
- **Problem:** One security rule ("private, user-owned, no symlink") exists in four contradictory copies.
  - The ancestor walk makes history **and token refresh** fail outright when any ancestor of `$XDG_STATE_HOME`/`$HOME/.local/state` is a symlink. Examples: `/home -> var/home` on Fedora Atomic, a dotfiles-managed `~/.local`, or a symlinked home on NAS mounts. **needs-check:** whether `$HOME` itself resolves through `/home` on those distros.
  - Storage, meanwhile, accepts a directory owned by another user as long as its mode is 0700.
- **Recommendation:**
  1. Pin first: copy the existing symlink and mode tests from `internal/storage`, `internal/history` and `internal/sendquota` into a table test `internal/privatefs/privatefs_test.go`. Add a case with a symlinked ancestor such as `t.TempDir()/real` and `t.TempDir()/link -> real`, and assert the chosen policy.
  2. Create `internal/privatefs` (unix + other build tags):
     ```go
     func CheckDir(path string) error                       // Lstat; not symlink; IsDir; owned by euid; perm&0o077==0
     func EnsureDir(path string) error                      // MkdirAll 0700; chmod leaf if created; CheckDir
     func CheckFileInfo(info fs.FileInfo) error             // regular, not symlink, owned, perm&0o077==0
     func GroupOrOtherReadable(info fs.FileInfo) bool
     func OpenNoFollow(path string, flag int, perm fs.FileMode) (*os.File, error)
     func WriteFileAtomic(ctx context.Context, path string, data []byte, perm fs.FileMode) error
     func SyncDir(dir string) error
     func Owned(info fs.FileInfo) bool
     func WithLock(ctx context.Context, path string, fn func() error) error // moved from sendquota/lock_unix.go
     ```
  3. Decide one ancestor policy and record it in `docs/adr/0011-private-file-policy.md`. Recommended: the leaf directory must not be a symlink and must be owned by euid with no group/other bits. Ancestors are resolved with `filepath.EvalSymlinks` and need only be non-writable by others (or are not checked). Do not reject symlinked ancestors.
  4. Migrate in this order, deleting each local copy and running that package's tests after each step: `storage` (credentials.go:649-799, filesystem.go), `sendquota` (quota.go, connection.go, leases.go, lock_unix.go), `history` (files.go, lock_unix.go), `cli/debug_open.go`/`debug.go`.
  5. Move `storage.ProbeWritableDir` and `storage.CheckReadableFile` (filesystem.go) to `privatefs`. Doctor is their only consumer; verify with grep.
  6. Make `runtimeauth` depend on `privatefs.WithLock` instead of `sendquota` (see SEC-011, step 6).
- **Target:** `internal/privatefs`
- **Depends on:** —
- **Skills:** security-and-hardening, clean-code-guard, refactoring-guru
- **Initial-review ref:** PLAN.md §10 A18

### SEC-027 — No logout for the default credential store and no Twitch token revocation

- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `internal/cli/accounts.go:30-80`, `internal/cli/cli.go:314-352`, `internal/storage/credentials.go:386-413`, `internal/auth/oauth.go:21-28`
- **Evidence:**
  - The command switch (cli.go:314-352) has `account`, `login`, `setup` and friends, but no `logout`.
  - `twi account remove NAME` (accounts.go:49-66) works only for named accounts, because `selectAccount(args[1])` makes `NAME` mandatory. The default `credentials.json` cannot be removed through the CLI.
  - `grep -rni revoke internal --include=*.go` (non-test) finds only an EventSub status message. Nothing calls Twitch's `POST https://id.twitch.tv/oauth2/revoke`.
  - `account remove` deletes the local file only, so the refresh token stays valid at Twitch.
- **Problem:** A user who wants to sign out, or who suspects a leak, has no supported way to clear the default store. Even for named accounts, deletion does not invalidate the refresh token, so a copy taken earlier (backup, leaked log, SEC-006 0644 file) keeps working. Credentials need an end-to-end deletion path.
- **Recommendation:**
  1. Pin first: a CLI test using `MemoryCredentialStore` (or `storagetest` after SEC-015) and an `httptest` revoke endpoint. `twi logout` calls revoke with `client_id` and the access token, then deletes the record. A revoke failure still deletes locally, prints a warning and exits 0. `twi account remove NAME` does the same.
  2. Add `auth.TokenEndpoint.Revoke(ctx, clientID string, token Secret) error` (SEC-002 file), defaulting to `https://id.twitch.tv/oauth2/revoke` with a form body `client_id`, `token`. Revoke both access and refresh tokens; for Twitch, revoking the access token is enough to kill the grant (needs-check).
  3. Add `internal/cli/logout.go` with `runLogout(ctx, args)`: flags `--account NAME` and `--local-only`. Load the record, revoke unless `--local-only`, then `DeleteCredentials`. Register it in the command switch at cli.go:314/328 and in completion and help.
  4. Make `account remove` reuse the same function.
  5. Document it in README and `docs/`.
- **Target:** `internal/cli/logout.go`; `internal/auth/tokenendpoint.go`
- **Depends on:** SEC-006 (so delete works on too-open files); SEC-002 recommended
- **Skills:** security-and-hardening, building-clis
- **Initial-review ref:** new

### SEC-028 — Login browser launched with a context-bound command is killed when login returns

- **Severity:** medium
- **Category:** correctness
- **Effort:** S
- **Locations:** `internal/cli/login.go:265-268`, `internal/cli/login.go:287`, `internal/cli/login.go:539-593`, `internal/cli/dependencies.go:100-106`
- **Evidence:**
  - `loginAndSaveCredentialsContext` creates `ctx, cancel := r.newLoginContext(opts.timeout)` and `defer cancel()` (265-268), then calls `r.openLoginBrowser(ctx, ...)` (287).
  - `openBrowser` runs `exec.CommandContext(ctx, path, candidate[1:]...)` (573). If the command is still running after `browserExitGracePeriod`, it returns nil: "Still running: it is a real browser holding the window open" (585-587).
  - `exec.CommandContext` kills the process (`os.Process.Kill`, SIGKILL) when ctx is done. That happens at function return via `defer cancel()`, on success as well as failure, and also on the login timeout.
  - The comment block at 539-542 is detached from any declaration (a blank line before `func openBrowser`). `browserExitGracePeriod` is a runner field (`dependencies.go:42`).
- **Problem:** With `$BROWSER=firefox` (or chromium) and no browser already running, the browser twi just started is SIGKILLed as soon as login completes. The user loses the window and any tabs opened in that instance, and the browser may report a crash on next start. With `xdg-open`, only the xdg-open shell is killed, unless it `exec`s the browser (**needs-check** per DE). The goroutine waiting on `cmd.Wait` is also tied to that process lifetime. This is a child-process ownership bug (transferable from rust-linux-apps: the TUI/CLI must not own the lifetime of a user application it launched).
- **Recommendation:**
  1. Pin first: a test with a fake `$BROWSER` script that sleeps 5s and writes a marker on SIGTERM/exit. Run `openBrowser` with a context, cancel the context, and assert the process is still alive. Use `exec.LookPath` on a temp script and skip on non-unix.
  2. Use `exec.Command` (no context) for the launch. Keep `ctx` only for the grace-period `select`. Set `cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}` (unix build file `browser_unix.go`) so terminal signals to twi do not reach the browser. Call `cmd.Process.Release()` once the grace period passes, and do not leave a goroutine waiting.
  3. Reattach the dangling comment to the `browserExitGracePeriod` field in `dependencies.go:42`.
  4. Move `openBrowser` to `internal/cli/browser.go` (part of SEC-010).
- **Target:** `internal/cli/browser.go`, `internal/cli/browser_unix.go`
- **Depends on:** —
- **Skills:** code-review-and-quality, rust-linux-apps (transferable lifecycle principle)
- **Initial-review ref:** new

### SEC-009 — Release and Pages workflows grant write permissions to build steps; release job restores a shared cache

- **Severity:** medium
- **Category:** security
- **Effort:** S
- **Locations:** `.github/workflows/release.yml:9-10`, `.github/workflows/release.yml:33-51`, `.github/workflows/release.yml:41`, `.github/workflows/pages.yml:15-18`, `.github/workflows/pages.yml:26-43`, `.github/workflows/snap.yml:72-73`
- **Evidence:**
  - `release.yml` has top-level `permissions: contents: write`. The single job `artifacts` then runs:
    - checkout without `persist-credentials: false`, so the write-capable token sits in `.git/config` for all later steps;
    - `GOTOOLCHAIN: auto` (downloads a toolchain);
    - `setup-go` with `cache: true` (41), which restores a Go module/build cache that other workflow runs (`ci.yml:44`) can populate;
    - `scripts/release-dry-run.sh` (51);
    - `python3 scripts/release-notes.py` (69).
  - `pages.yml:15-18` grants `pages: write` and `id-token: write` at workflow level, so the `build` job running `scripts/build-site.sh` gets them. Only `deploy` (45-56) needs them.
  - `snap.yml:72-73` interpolates `${{ steps.build.outputs.snap }}` directly into a `run:` script.
- **Problem:** Least privilege is broken. Any compromised build dependency, toolchain download, poisoned cache entry or script can push tags, rewrite releases or mint Pages OIDC tokens. The token is needed only in the final publish step.
- **Recommendation:**
  1. `release.yml`: set top-level `permissions: contents: read`, and split into two jobs.
     - `artifacts` (`contents: read`): checkout with `persist-credentials: false`, `setup-go` with `cache: false` (release builds must not consume caches written by other refs), build, then `upload-artifact`.
     - `publish` (`needs: artifacts`, `if: startsWith(github.ref, 'refs/tags/')`, `permissions: contents: write`): sparse checkout of `scripts/release-notes.py` and `CHANGELOG.md` only, with `persist-credentials: false`, then `download-artifact`, then the existing `gh release` commands.
  2. `pages.yml`: top-level `permissions: contents: read`. Add `permissions: { pages: write, id-token: write }` on the `deploy` job only. Fix the comment at line 14.
  3. Add `persist-credentials: false` to every `actions/checkout` in `ci.yml`, `dependency-review.yml`, `pages.yml` and `snap.yml`.
  4. `snap.yml`: add `env: SNAP_FILE: ${{ steps.build.outputs.snap }}` to the step and use `"$SNAP_FILE"` in the script.
  5. Extend `scripts/verify-action-pins.py`, or add `scripts/verify-workflow-permissions.py` run in CI, to fail on top-level `write` permissions and on `cache: true` in `release.yml`.
  6. Verify: run `actionlint` if available, plus a manual `workflow_dispatch` dry run of release.
- **Target:** `.github/workflows/*.yml`; `scripts/verify-action-pins.py`
- **Depends on:** —
- **Skills:** security-and-hardening, github-actions-advanced
- **Initial-review ref:** PLAN.md §10 A21

### SEC-010 — cli/login.go is a 602-line god file mixing flags, orchestration, HTTP server, browser launcher and output

- **Severity:** medium
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/cli/login.go:1-602`, `internal/cli/login.go:225-328`, `internal/cli/login.go:378-431`, `internal/cli/login.go:433-537`, `internal/cli/login.go:539-602`, `internal/cli/login_device.go:15-53`
- **Evidence:** Top-level funcs:
  - `parseLoginFlags` (101) and `runLoginContext` (153);
  - `loginAndSaveCredentialsContext` (225-328: 103 lines, 8 failure exits);
  - `writeDefaultConfigIfMissing` (334), `rejectPositionalArgs` (352), `validateLoginConfig` (361);
  - `printLoginDryRun`/`printLoginSuccess`/`printLoginError` (378-431);
  - `localLoginCallbackWaiter` with `newLocalLoginCallbackWaiter`/`Wait`/`Close`/`validateLocalLoginRedirectURI` (433-537);
  - `openBrowser` (544-593) and `loginCapabilityScopes` (595-602).

  Smells:
  - Optional-parameter variadics: `printLoginDryRun(..., capability ...string)` (378), `printLoginSuccess(..., account ...string)` (399), `loginCapabilityScopes(capability ...string)` (595).
  - `loginCapabilityScopes` discards the error from `auth.CapabilityScopes` (600).
  - A dangling doc comment (539-542).
  - `login_device.go` duplicates the save/print use case with a different exit-code contract (SEC-019).
- **Problem:** An HTTP adapter, an OS-process adapter, the application use case (log in, then save) and presentation share one file in the CLI package. The use case cannot be tested without the runner.
- **Recommendation:**
  1. Pin first: the existing `cli_test.go`/`login_test.go`/`login_device_test.go` login cases stay green. Add a waiter test for SEC-008.
  2. Move `localLoginCallbackWaiter`, `newLocalLoginCallbackWaiter`, `Wait`, `Close` and `validateLocalLoginRedirectURI` to `internal/cli/login_callback.go`. Then move them to `internal/auth/loopback` as `func Listen(redirectURI string) (*Waiter, error)` and `func (w *Waiter) Wait(ctx, expected auth.Secret) (auth.LoginCallback, error)`.
  3. Move `openBrowser` to `internal/cli/browser.go` and fix it per SEC-028.
  4. Move the `print*` helpers and `presentMissing` to `internal/cli/login_output.go`.
  5. Replace the variadics with plain parameters: `printLoginDryRun(stdout, cfg, redirectURI, timeout, capability string)`, `printLoginSuccess(stdout, result, redactor, account string)`, `loginCapabilityScopes(capability string) ([]auth.Scope, error)`. Return the error and map it to exit 2.
  6. After SEC-012, extract `internal/credentials/login.go`: `type LoginService struct { Flow auth.LoginFlow; Store storage.CredentialStore; Callback CallbackWaiter; OpenBrowser func(ctx context.Context, url string) error; Now func() time.Time }` with `Run(ctx, req auth.LoginRequest, events LoginEvents) (auth.LoginResult, error)`. Add a sibling `DeviceLoginService` sharing the save step. The CLI keeps flag parsing, config loading, logger wiring and exit-code mapping.
- **Target:** `internal/cli/login_callback.go`, `internal/cli/browser.go`, `internal/cli/login_output.go`; `internal/credentials/login.go`
- **Depends on:** SEC-028, SEC-008
- **Skills:** code-perfection, clean-code-guard, refactoring-guru
- **Initial-review ref:** PLAN.md §10 A1, A11

### SEC-011 — runtimeauth.Manager holds its write lock across network refresh, file lock and persistence; constructor ordering bug

- **Severity:** medium
- **Category:** concurrency
- **Effort:** M
- **Locations:** `internal/runtimeauth/manager.go:42-53`, `internal/runtimeauth/manager.go:64-78`, `internal/runtimeauth/manager.go:110-128`, `internal/runtimeauth/manager.go:129-182`, `internal/cli/producer_bootstrap.go:31-40`, `internal/cli/runtime_auth.go:65`, `internal/cli/cli.go:99`
- **Evidence:**
  - `Validate` takes `m.mu.Lock()`, then under the lock runs: the validator HTTP call, `refreshLocked` (file lock via `sendquota.WithAccountLock`, `Reload` from disk, HTTP POST, `Persist` to disk), then a second validation (64-78). `Refresh` does the same (121-128).
  - `Token()`, `Identity()`, `Credentials()` and `Scopes()` take an RLock and block meanwhile. `producer_bootstrap.go` passes `manager.Token` as the Helix `OAuthTokenSource`.
  - `New()` builds the default validator from `cfg.HTTPClient` (43-45) **before** defaulting `HTTPClient` (46-48), so the validator gets a nil client and uses its own default.
  - `ValidateIfDue` checks under RLock, then calls `Validate` (check-then-act), so concurrent callers double-validate.
  - `liveIRCConfig` (cli.go:99) calls `sharedIRCRefresh`, which calls `runtimeauth.New` (runtime_auth.go:65) on **every** IRC factory call (every reconnect). In-process coordination therefore spans one connection only; the file lock is the only cross-instance guard.
- **Problem:** A slow token endpoint (15s timeout, two HTTP calls, plus the file-lock wait) freezes every token reader, including Helix calls in the producer path. Holding a mutex across I/O is a resource-ownership smell. PLAN §9 asks for singleflight coordination.
- **Recommendation:**
  1. Pin first: a `-race` test in `internal/runtimeauth`. A stub `Validator` blocks for 1s inside `Validate`, and `Token()` must return within 50ms.
  2. Use `golang.org/x/sync/singleflight` (already in `go.mod:45` as indirect; promote it to direct) with key `"refresh"`. Alternatively use a `refreshing chan struct{}` field.
  3. `Validate`: snapshot creds under RLock, call the validator without the lock, then Lock only to apply the result if `m.config.Credentials.OAuthToken` is still the token that was validated. Otherwise re-validate once.
  4. `refreshLocked` becomes `refresh(ctx)` via singleflight. It does I/O unlocked and swaps creds under Lock.
  5. `New()`: default `HTTPClient` first, then build the validator with it.
  6. Replace `sendquota.WithAccountLock(ctx, "auth-lock", ...)` with `privatefs.WithLock` (SEC-007). Authentication must not depend on the send-quota bounded context.
  7. Build one `Manager` per account per process. Create it once in the chat runner and pass it into `liveIRCConfig`, instead of creating one per reconnect.
- **Target:** `internal/runtimeauth/manager.go`
- **Depends on:** SEC-002, SEC-007
- **Skills:** clean-code-guard, code-review-and-quality, golang-concurrency
- **Initial-review ref:** PLAN.md §9 Authentication seam

### SEC-012 — Credential use cases live in cli.go and runtime_auth.go, with two diverging refresh-persist paths

- **Severity:** medium
- **Category:** boundary
- **Effort:** L
- **Locations:** `internal/cli/cli.go:89-129`, `internal/cli/cli.go:286-295`, `internal/cli/cli.go:1060-1108`, `internal/cli/cli.go:1136-1243`, `internal/cli/runtime_auth.go:16-84`, `internal/cli/credential_holder.go:22-75`
- **Evidence:**
  - `cli.go` holds:
    - `credentialLoadStatus` (286-295) and `applyStoredCredentials` (1060-1108: source precedence plus named-account clearing at 1096-1100);
    - `applyCredentialRecord` (1163-1180);
    - three duck-typed interface probes, `credentialStorePath/Label/Location` (1136-1161), which test for `Path()`, `StoreLabel()` and `StoreLocation()` that only `*CredentialFileStore` implements (credentials.go:284-301);
    - `persistRefreshedIRCCredentials` (1186-1208) and `refreshedCredentialRecord` (1210-1243, which updates TokenType/Scopes/ExpiresAt/UpdatedAt and resets identity on a login change).
  - `runtime_auth.go:31-42`, the `Persist` used after a `runtimeauth` refresh, writes only `AccessToken` and `RefreshToken`, leaving `ExpiresAt`, `UpdatedAt`, `Scopes` and `TokenType` stale.
  - `liveIRCConfig` (cli.go:101-128) switches between the two paths through a captured `refreshedByManager` bool.
  - The `sharedIRCRefresh` Persist wrapper always returns nil and smuggles the error through a mutex-guarded captured variable (runtime_auth.go:53-64).
  - Named-account mode keeps the environment `ClientSecret` (cli.go:1096-1100). This is intended per `docs/adr/0010-explicit-accounts-and-shared-live-runtime.md:44-45`, so it is not a bug.
  - Style: `runtime_auth.go:6` places a module import inside the stdlib import group.
- **Problem:** The credential bounded context's use cases (resolve effective credentials, persist a rotation, report source precedence) sit in the CLI adapter, which is already a 1394-line god file. The same rule, "how a refreshed token is saved", has two implementations with different results. After a `runtimeauth` refresh, the stored `ExpiresAt` stays stale, and `twi account show` and doctor report it.
- **Recommendation:**
  1. Pin first:
     - precedence tests (env > config > store; `AccessTokenShadowed`);
     - named-account isolation (username/token/refresh/client-id cleared, secret kept per ADR 0010);
     - a refresh persisted through `configureStoredRuntimeAuth.Persist` updates `ExpiresAt` and `UpdatedAt`. This needs SEC-002 step 3 so `runtimeauth` keeps `expires_in`.
  2. Create `internal/credentials` (application layer; imports `auth`, `storage`, `config`; never imported by `auth`/`storage`):
     ```go
     type Source int // SourceEnv, SourceConfig, SourceStore
     type Resolution struct { Credential auth.Credential; Source Source; Store storage.CredentialStore; Record storage.CredentialRecord; StoreErr error; Shadowed bool }
     func Resolve(ctx context.Context, tc config.TwitchConfig, store storage.CredentialStore, named bool) (Resolution, error) // from applyStoredCredentials + applyCredentialRecord
     func ApplyRotation(base storage.CredentialRecord, login, clientID string, rot auth.Rotation, now time.Time) storage.CredentialRecord // from refreshedCredentialRecord
     func PersistRotation(ctx context.Context, store storage.CredentialStore, base storage.CredentialRecord, login, clientID string, rot auth.Rotation, now time.Time) error
     type Holder struct{...} // moved from cli/credential_holder.go
     ```
  3. `configureStoredRuntimeAuth.Persist` calls `credentials.PersistRotation`. Delete the hand-rolled two-field mutation at runtime_auth.go:39-41.
  4. Once there is one refresher (SEC-002 step 4, SEC-011 step 7), delete `persistRefreshedIRCCredentials`, the `refreshedByManager` flag and the error-smuggling wrapper. `irc.Config.OnOAuthRefresh` becomes a plain notification.
  5. Replace the three probes with `type Describer interface { Label() string; Location() string }` in `internal/storage`, implemented by `*CredentialFileStore`, and do one type assertion in `credentials.Resolve`.
  6. Fix the import grouping at runtime_auth.go:3-14 (`goimports -w`).
- **Target:** `internal/credentials`
- **Depends on:** SEC-001, SEC-002
- **Skills:** clean-code-guard, code-perfection, refactoring-guru
- **Initial-review ref:** PLAN.md §10 A1, A6, A11

### SEC-017 — doctor.go (664 lines) claims to be read-only and UI-free but creates directories and transitively imports Bubble Tea and lipgloss

- **Severity:** low
- **Category:** god-file
- **Effort:** M
- **Locations:** `internal/doctor/doctor.go:1-10`, `internal/doctor/doctor.go:25-31`, `internal/doctor/doctor.go:323-336`, `internal/storage/filesystem.go:27-49`
- **Evidence:**
  - The package doc says "a read-only check" and "imports neither Bubble Tea nor lipgloss" (1-10).
  - `cacheCheck` calls `storage.ProbeWritableDir`, which does `os.MkdirAll(dir, 0700)` and creates/removes a temp file (filesystem.go:29-49).
  - Imports include `internal/render`, `internal/theme` and `internal/animation`, used only to validate feature-mode strings.
  - `go list -deps ./internal/doctor` includes `charm.land/bubbletea/v2` and `charm.land/lipgloss/v2`.
  - The file mixes config, credential/token, network, terminal, filesystem, feature and redaction checks.
- **Problem:** A diagnostic has side effects: `twi doctor` creates `~/.cache/twi`. The package doc is false. Doctor depends on presentation packages for a config-validation concern.
- **Recommendation:**
  1. Split into:
     - `doctor/checks_config.go` (config path, username, channels, feature modes, stream status);
     - `doctor/checks_token.go` (`credentialCheck`, `clientSecretCheck`, `tokenValidationCheck` and its detail helpers);
     - `doctor/checks_terminal.go` (terminal, color, mouse, `envMap`);
     - `doctor/checks_fs.go` (`cacheCheck`, legacy asset cache checks, `directorySize`);
     - `doctor/checks_network.go` (IRC reachability);
     - `doctor/redact.go` (`sensitiveRedactor`, `sensitiveValues`);
     - `doctor.go` keeps the types and `RunWithOptions`.
     Use `grep -n '^func' internal/doctor/doctor.go` to assign every func.
  2. Make `cacheCheck` non-mutating: `os.Stat`. If the directory is missing, report OK with "will be created on first use". If it exists, probe with `os.CreateTemp` + remove (no `MkdirAll`).
  3. Add `config.ValidateFeatureModes(FeatureConfig) []string`, backed by allowlists owned by config: plain string sets of the legal values. `render`/`animation` either reference those constants, or a test asserts the sets match. Doctor then drops its `render`, `theme` and `animation` imports.
  4. Verify: `go list -deps ./internal/doctor | grep -c -E 'bubbletea|lipgloss'` returns 0. Fix the package doc.
- **Target:** `internal/doctor/checks_*.go`; `internal/config`
- **Depends on:** SEC-018 (theme import)
- **Skills:** code-perfection, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A12

### SEC-008 — Local OAuth callback consumes the first request regardless of state and rebuilds the URL from the Host header

- **Severity:** low (downgraded from medium: availability-only impact, short window, user can retry)
- **Category:** security
- **Effort:** S
- **Locations:** `internal/cli/login.go:458-489`, `internal/cli/login.go:491-504`, `internal/cli/login.go:544-575`, `internal/auth/oauth.go:147-160`
- **Evidence:**
  - The handler pushes `"http://" + r.Host + r.URL.RequestURI()` into the 1-slot `done` channel for any GET on the path (469-476). Later requests get 409.
  - `Wait` re-parses that string with `http.NewRequest` (494).
  - State is checked only later, in `CompleteLogin` → `validateOAuthCallbackState` (oauth.go:152).
  - The server sets only `ReadHeaderTimeout` (479).
  - The authorization URL, including `state`, is passed on argv to `$BROWSER`/`xdg-open` (login.go:553-573), where other local users can read it through `/proc/<pid>/cmdline`. This was reviewer item SEC-020, merged here.
- **Problem:**
  - Any local process can hit the callback first with a garbage `code`/`state`. So can a web page, unless the browser's Private Network Access rules block it (needs-check per browser). That consumes the slot, the real Twitch redirect gets 409, and login fails.
  - A local attacker who reads the state from argv can also complete a login-CSRF by injecting their own `code` with the victim's `state`. twi then saves the attacker's account. The impact is low: the victim chats as the wrong account, and the success output shows the login.
  - Rebuilding a URL from the client-controlled Host header is needless.
- **Recommendation:**
  1. Pin first: a test on `localLoginCallbackWaiter`. A wrong-state request gets 400 and does not consume the slot, and a following correct-state request completes.
  2. Pass the expected state into the waiter (`Wait(ctx, expected)` already receives it). Have `Wait` store it before the browser opens, through a `SetExpectedState(auth.Secret)` method or the constructor. The handler compares `r.URL.Query().Get("state")` with `subtle.ConstantTimeCompare` and pushes only matching requests (including `error=` denials with a matching state).
  3. Send `url.Values` through the channel instead of a URL string. Add `auth.LoginCallbackFromQuery(values url.Values, expected Secret) LoginCallback` and make `LoginCallbackFromRequest` call it. Delete the `http.NewRequest` round-trip.
  4. Set `ReadTimeout`, `WriteTimeout` and `IdleTimeout` to 10s, add `Cache-Control: no-store` and `Referrer-Policy: no-referrer` to the success response, and reject requests whose `r.Host` is not the configured `host:port` (DNS-rebinding hygiene).
  5. Argv exposure of state: there is no portable alternative for `xdg-open`. Add a comment naming the accepted risk. Keep the test that the URL is registered with `logger.WithSecrets` (login.go:276).
- **Target:** `internal/cli/login_callback.go` (after SEC-010); `internal/auth/login.go`
- **Depends on:** —
- **Skills:** security-and-hardening, security-best-practices, code-audit
- **Initial-review ref:** new

### SEC-013 — textsafe passes raw C1 bytes inside invalid UTF-8 and omits ALM (U+061C)

- **Severity:** low (downgraded: EventSub JSON decoding already maps invalid UTF-8 to U+FFFD; only raw IRC bytes can carry it)
- **Category:** security
- **Effort:** S
- **Locations:** `internal/textsafe/textsafe.go:32-47`, `internal/textsafe/textsafe.go:56-82`
- **Evidence:**
  - `Display` and `NeedsSanitizing` `range` over the string. A lone byte `0x9b` (8-bit CSI) decodes as `utf8.RuneError` (U+FFFD), and `unicode.IsControl(0xFFFD)` is false. So `NeedsSanitizing` returns false and `Display` returns the original string with the raw `0x9b` byte at line 59.
  - When some other unsafe rune is present, the slow path (63-68) re-encodes the invalid byte as U+FFFD. The two paths are inconsistent.
  - `isBidiControl` (32-42) omits U+061C ARABIC LETTER MARK.
- **Problem:** Remote IRC text with invalid UTF-8 keeps 8-bit C1 controls. Terminals that honour C1 (non-UTF-8 locales, some emulators) may interpret a CSI. **needs-check:** whether Twitch IRC can deliver invalid UTF-8. The fix is a few lines.
- **Recommendation:**
  1. Pin first: add to the `internal/textsafe` tests:
     - `Display("a\x9b2Jb")` contains no `0x9b` byte and `utf8.ValidString(result)` is true;
     - `Display("؜")` is `""`;
     - `Display("hello")` returns the same string header (no allocation; `testing.AllocsPerRun` == 0).
  2. In `NeedsSanitizing`, iterate with `utf8.DecodeRuneInString`. Return true on `(utf8.RuneError, 1)`. In `Display`, drop such bytes (consistent with "dropped rather than replaced").
  3. Add `'؜'` to `isBidiControl`. Decide on U+2028/U+2029 and document the choice.
- **Target:** `internal/textsafe/textsafe.go`
- **Depends on:** —
- **Skills:** security-and-hardening, code-audit
- **Initial-review ref:** PLAN.md §10 A18

### SEC-014 — Terminal-safety sanitisation at ingest is applied by IRC and Helix but not EventSub; the package doc says the opposite

- **Severity:** low
- **Category:** security
- **Effort:** S
- **Locations:** `internal/twitch/irc/normalize.go` (27 `textsafe.Display` calls), `internal/twitch/helix/*.go` (channels, users, games, followers and others call textsafe), `internal/twitch/eventsub/normalize.go:70-72`, `internal/twitch/eventsub/control.go:55`, `internal/textsafe/textsafe.go:12-15`, `internal/render/fragment.go:207-223`
- **Evidence:**
  - IRC and Helix sanitise at ingest.
  - `eventsub/normalize.go:70-72` copies `data.Message.Text`, `data.ChatterName` and `data.Reply.Body` raw, and `control.go:55` copies notice `Text`/`SystemText`/`DisplayName` raw.
  - The textsafe package doc (12-15) says wire text is kept intact and cleaned at the terminal. `render/fragment.go:207-215` says the strip happens there "in addition to the one at IRC ingestion".
  - EventSub is imported only by headless CLI paths (`internal/cli/record.go`, `eventsub_data.go`, `live_data.go`, `consume_options.go`), not by `internal/app`. EventSub text therefore reaches history and stdout (through `output` encoders), not the TUI.
- **Problem:** There are two policies at once. History stores sanitised text for IRC and raw text for EventSub, so the same message differs by transport. A later TUI consumer of EventSub (PLAN A23) would depend on the sink-side strip being complete. The documented rule does not match the code.
- **Recommendation:**
  1. Decide the rule and record it in `docs/adr/0012-terminal-text-sanitisation.md`. Recommended: since IRC and Helix already sanitise at ingest, make ingest the domain rule ("normalized `twitch.Event` text is display-safe") and keep the sink strips as defence in depth.
  2. Apply `textsafe.Display` to the same fields in `eventsub/normalize.go` and `eventsub/control.go` as `irc/normalize.go` does: Text, DisplayName, SystemText, reply body/author, fragment texts and badge info.
  3. Add a transport-parity test in `internal/twitch` (or `internal/cli`) that feeds the same hostile payload (`"\x1b]0;pwn\x07hi"`) through both normalizers and asserts equal `Text`.
  4. Update the textsafe package doc (12-15).
- **Target:** `internal/twitch/eventsub/normalize.go`, `internal/twitch/eventsub/control.go`, `internal/textsafe/textsafe.go`
- **Depends on:** —
- **Skills:** security-and-hardening, clean-code-guard
- **Initial-review ref:** PLAN.md §10 A18, A23

### SEC-015 — Test fakes exported from production packages

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/storage/credentials.go:415-550`, `internal/storage/credentials.go:903-912`, `internal/auth/fake_login.go:1-170`
- **Evidence:**
  - `MemoryCredentialStore` (with `SetErrors`/`SavedRecords`, which retain raw secrets), `FailingCredentialStore` and `FakeLoginFlow` are exported from non-`_test` files.
  - Only tests reference them: `internal/cli/{cli_test,accounts_test,login_device_test}.go`, `internal/auth/login_test.go:116,171` and `internal/storage/credentials_test.go:568,615`.
  - Correction to the reviewer: Go's linker drops unreferenced types and methods, so these do **not** ship in the `cmd/twi` binary. The cost is API surface and the risk of production wiring by mistake.
- **Problem:** The production API grows with doubles that record secrets, and the boundaries between port and test support blur.
- **Recommendation:**
  1. Create `internal/storage/storagetest/fakes.go` (package `storagetest`). Move `MemoryCredentialStore`, `NewMemoryCredentialStore`, `FailingCredentialStore` and `cloneCredentialRecords`, using `CredentialRecord.Clone()`.
  2. Move `TestMemoryCredentialStore*` (credentials_test.go:568-630 or so) to `internal/storage/storagetest/fakes_test.go`. They are `package storage` tests today, and storage tests cannot import `storagetest` without a cycle.
  3. Create `internal/auth/authtest/fake_login.go` and move `FakeLoginFlow`, its outcome types and `ErrFakeLoginFlowNoResult`. Move `TestFakeLoginFlow*` (login_test.go:116-200 or so) with them. Add exported `Clone()` methods on `LoginRequest`/`LoginChallenge`/`LoginResult` if the fake needs deep copies.
  4. Update imports in the `internal/cli` tests.
  5. Verify: `go build ./... && go test ./internal/auth/... ./internal/storage/... ./internal/cli/...`, and `go list -deps ./cmd/twi | grep -E 'storagetest|authtest'` is empty.
- **Target:** `internal/storage/storagetest`; `internal/auth/authtest`
- **Depends on:** SEC-003
- **Skills:** clean-code-guard, code-perfection
- **Initial-review ref:** new

### SEC-016 — Four redaction vocabularies; credential-key regex lacks word boundaries

- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/auth/secret.go:23-27`, `internal/auth/secret.go:136-150`, `internal/config/config.go:553-612`, `internal/debuglog/debuglog.go:203-241`, `internal/doctor/doctor.go:627-641`
- **Evidence:**
  - `credentialKeyPattern` (secret.go:26) is `(?i)((?:...|state|code)(?:["']?\s*[:=]\s*["']?))[^"'\s&?]+` with no leading boundary. `statuscode=500`, `unicode: x` and `error code: 400` are all redacted.
  - There is no pattern for the `OAuth <token>` header (see SEC-005).
  - `config.secretMarkers` (config.go:556), `debuglog.credentialMarkers` (debuglog.go:206) and `doctor.sensitiveValues` (doctor.go:634-641) are separate lists. `sensitiveValues` re-implements the `oauth:` prefix split that `auth.mergeSecretStrings` (secret.go:175-177) already does.
- **Problem:** Knowledge duplication around a security control. A credential key added to one list is missed by the others, and the over-redaction hides diagnostic detail.
- **Recommendation:**
  1. Pin first: a table test over `auth.Redactor.Redact`, `config.RedactDisplayValue`, `debuglog.Logger.Redact` and `doctor.sensitiveRedactor`:
     - `access_token=x` must redact;
     - `oauth:"x"` must redact;
     - `unicode: y` must not redact;
     - `status code: 500` must not redact;
     - `statuscode=500` must not redact.
  2. Create `internal/auth/redact_markers.go`: `var CredentialKeys = []string{"access_token","access-token","refresh_token","refresh-token","oauth_token","oauth-token","client_secret","client-secret","authorization_code","code_verifier","code_challenge","state","code"}`. Build `credentialKeyPattern` from it with a `(?:^|[^a-z0-9_])` prefix capture group, keeping the `${1}` replacement semantics.
  3. Expose `auth.ContainsCredentialMarker(s string, mode MarkerMode)`, where `MarkerStrict` matches only `key=`/`key:` (for config) and `MarkerLoose` also matches bare words (for debuglog). Replace both local lists with it. Keep the debuglog comment's intent (226-232) by keeping the modes distinct.
  4. Delete `doctor.sensitiveValues` and build the redactor directly with `auth.NewRedactor(auth.NewSecret(cfg.Twitch.OAuthToken), ...)`. The prefix split already happens in `mergeSecretStrings`.
- **Target:** `internal/auth/redact_markers.go`
- **Depends on:** SEC-005 (OAuth header pattern)
- **Skills:** clean-code-guard, security-and-hardening
- **Initial-review ref:** new

### SEC-018 — config package depends on theme and twitch; secrets and UI settings share one struct

- **Severity:** low
- **Category:** boundary
- **Effort:** M
- **Locations:** `internal/config/config.go:13-14`, `internal/config/config.go:32-82`, `internal/config/config.go:84-89`, `internal/config/config.go:524-531`
- **Evidence:**
  - `go list -deps ./internal/config` shows that config imports `internal/theme`, `internal/auth` and `internal/twitch`.
  - `FeatureConfig.ThemeCustom theme.Palette` (54) and `Config.ResolveTheme` (86-89) depend on theme. `normalizeChannels` (529-531) delegates to `twitch.NormalizeChannels`.
  - `Config` aggregates `TwitchConfig` (secrets), `FeatureConfig` (UI) and `DebugConfig`, and the whole value is passed to UI code paths.
- **Problem:** Configuration is an infrastructure adapter, but it depends on UI (`theme`) and protocol (`twitch`) packages and puts credential material next to UI preferences. Every config consumer receives secrets. PLAN A12 is still open.
- **Recommendation:**
  1. Change `ThemeCustom` to `map[string]string`, or a config-owned `ThemeColors` struct of strings. Move `ResolveTheme` to `theme.FromConfig(name string, custom config.ThemeColors) theme.Palette` and update the callers (`grep -rn ResolveTheme internal`).
  2. Keep `twitch.NormalizeChannels` (channel identity is a domain rule, and `twitch` is a domain package) but document the allowed edge `config -> twitch` in `docs/architecture.md`. Alternatively move channel normalisation to the CLI composition root.
  3. Pass only the needed sub-struct to consumers. App/render get `FeatureConfig`, doctor gets `TwitchConfig` through the SEC-012 `credentials.Resolution`, so secrets stop flowing into `internal/app`.
  4. Verify: `go list -deps ./internal/config | grep internal/theme` is empty.
- **Target:** `internal/config`; `internal/theme`
- **Depends on:** SEC-001
- **Skills:** clean-code-guard, code-perfection
- **Initial-review ref:** PLAN.md §10 A12

### SEC-019 — Device login hides the storage error cause, uses inconsistent exit codes and skips debug logging

- **Severity:** low
- **Category:** error-handling
- **Effort:** S
- **Locations:** `internal/cli/login_device.go:21-25`, `internal/cli/login_device.go:36-39`, `internal/cli/login_device.go:47-50`, `internal/cli/login.go:190-213`, `internal/cli/login.go:249-256`
- **Evidence:**
  - `if err != nil || store == nil { fmt.Fprintln(stderr, "device login: private credential storage unavailable"); return 7 }` discards `err`, for example `ErrInsecureCredentialPermissions` with the path.
  - The browser flow prints the redacted cause and returns 1 (login.go:249-256). Device returns 7 for store and write errors and 1 for flow errors.
  - `runLoginContext` opens the debug logger (login.go:190) but calls `deviceLoginAndSave(ctx, cfg, opts, stdout, stderr)` without it (212), so device login logs nothing.
- **Problem:** A swallowed error: a user with a 0755 config directory gets no actionable message. Two implementations of one use case diverge in exit-code contract and observability.
- **Recommendation:**
  1. Pin first: a test that a store constructor returning `ErrInsecureCredentialPermissions` makes device login print the redacted cause.
  2. Replace 21-25 with `printLoginError(stderr, "prepare credential storage", err, request.Redactor())`, keeping the nil-store message when `err == nil`.
  3. Add `internal/cli/exitcodes.go` with named constants (`exitOK=0`, `exitFailure=1`, `exitUsage=2`, `exitAuth=3`, `exitRemote=4`, `exitLocal=7`, matching `dataErrorCode` in live_data.go:84-95 and PLAN §7). Use them in both login flows.
  4. Pass `logger` into `deviceLoginAndSave`, add the challenge and token secrets with `WithSecrets`, and log begin/wait/save events like the browser flow.
- **Target:** `internal/cli/login_device.go`; `internal/cli/exitcodes.go`
- **Depends on:** —
- **Skills:** clean-code-guard
- **Initial-review ref:** PLAN.md §7 Exit status

### SEC-021 — Device challenge and token validation packed into single-line compound conditions

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/auth/device.go:86-140`, `internal/auth/device.go:105`, `internal/auth/device.go:117`, `internal/auth/device.go:139`, `internal/auth/device.go:149`, `internal/auth/device.go:184`, `internal/auth/device.go:202`
- **Evidence:**
  - Line 105 ORs 8 checks, line 117 ORs 6 and line 184 ORs 6.
  - `BeginDevice` is 55 lines with a high branch count.
  - The return literals at 139 and 202 and the form literal at 149 exceed 200 columns.
  - Rejection paths mostly share generic error text, so tests cannot tell which rule fired.
- **Problem:** Security validation that is hard to review and to test rule by rule.
- **Recommendation:**
  1. Pin first: a table test with one case per rejection rule, asserting distinct sentinels: `ErrDeviceChallengeInvalid`, `ErrDeviceUserCode`, `ErrDeviceVerificationURL`, `ErrDeviceTokenResponse`.
  2. Extract into `internal/auth/device_validate.go`: `validateDeviceAuthorization(decoded deviceAuthorizationResponse) error`, `validateUserCode(code string) error`, `validateVerificationURL(raw, userCode, deviceCode string) (*url.URL, error)`, `validateDeviceToken(decoded oauthTokenResponse) error` and `classifyDevicePollError(status int, data []byte) (devicePollAction, error)`.
  3. Break the struct literals across lines and add doc comments to the exported `DeviceChallenge`, `DeviceLoginConfig` and `TwitchDeviceLogin`.
- **Target:** `internal/auth/device_validate.go`
- **Depends on:** SEC-002 (if the poll moves into `TokenEndpoint`, extract there instead)
- **Skills:** code-complete, code-perfection, clean-code-guard
- **Initial-review ref:** new

### SEC-022 — Setup wizard re-implements channel normalisation with the known-buggy order, skips validation, and prints the raw config path

- **Severity:** low
- **Category:** duplication
- **Effort:** S
- **Locations:** `internal/cli/setup.go:291-301`, `internal/cli/setup.go:393-402`, `internal/cli/setup.go:233`, `internal/cli/setup.go:169`, `internal/config/config.go:524-531`
- **Evidence:**
  - `normalizeSetupChannels` does `strings.TrimSpace(strings.TrimPrefix(value, "#"))` (396). `config.go:524-528` documents exactly this order as the bug fixed by delegating to `twitch.NormalizeChannels`: `" #beta"` keeps its `#`.
  - The wizard does no `twitch.ParseChannel` validation.
  - `setup.go:233` prints `cfg.Path` raw, while 169 uses `config.RedactDisplayValue`.
- **Problem:** A duplicated domain rule (channel identity) with a known divergence. Invalid channel names typed in the wizard are persisted.
- **Recommendation:**
  1. Pin first: a wizard test where input `" #beta, Bad Name!"` re-prompts or errors on `Bad Name!` and yields `beta` for `" #beta"`.
  2. Delete `normalizeSetupChannels` and use `twitch.NormalizeChannels`, plus `twitch.ParseChannel` per entry with a re-prompt on error.
  3. Use `config.RedactDisplayValue(cfg.Path)` at setup.go:233.
- **Target:** `internal/cli/setup.go`
- **Depends on:** —
- **Skills:** clean-code-guard, code-perfection
- **Initial-review ref:** PLAN.md §10 A13

### SEC-023 — History SQL alias rewriting by string replace and duplicated TimeField mapping

- **Severity:** low
- **Category:** smell
- **Effort:** S
- **Locations:** `internal/history/redaction_migration.go:15-29`, `internal/history/query.go:83-87`, `internal/history/coverage.go:244-251`, `internal/history/store.go:241`, `internal/history/store.go:434-440`, `internal/history/store.go:502`
- **Evidence:**
  - All user values are bound parameters, so there is no injection today.
  - `replyRedactionSQL` (24-29) rewrites aliases with `strings.ReplaceAll(effectiveDeletedSQL(), "e.", "parent.")`, and also `"e."` → `"erased."` on `legacyNoticeIdentity`. Any future identifier or literal containing `e.` would be rewritten silently.
  - The `TimeField` → column mapping exists twice: `query.go:83-87` rejects unknown values, while `coverage.go:248-251` silently defaults.
  - Internally generated constants are spliced into SQL: `id` at store.go:241 and `strconv.FormatInt` at 502.
  - `appendRecord` checks `len(payload)` before the `json.Marshal` error (434-440). This is harmless, because `payload` is nil on error, but it reads wrong.
  - Correction: the reviewer cited `redaction_migration.go:124-139`, but the file is 90 lines. Dropped: the reviewer's TOCTOU/`O_NOFOLLOW` sub-item. The sqlite driver opens the path itself, so an `O_NOFOLLOW` pre-touch would not cover it, and the private-directory owner check already confines the race to the same user.
- **Problem:** Correct today but fragile: stringly-typed SQL composition invites future logic slips.
- **Recommendation:**
  1. Pin first: the existing history redaction and query tests (`go test ./internal/history/...`).
  2. Add `type TimeField string` with `func (f TimeField) column() (string, error)` in `query.go`, and use it in both `read` and `CheckRetention`. Unknown values return an error in both.
  3. Change `effectiveDeletedSQL(alias string)`, `legacyNoticeIdentity(alias string)` and `replyRedactionSQL(alias string)` to build the text with `fmt.Sprintf`/`strings.NewReplacer` over a `{a}` placeholder, using a validated alias constant (`"e"`, `"parent"`, `"erased"`). Remove `strings.ReplaceAll`.
  4. Bind `r.EventAt.UnixNano()` as a parameter at store.go:502. `id` at 241 can stay (generated hex) but bind it if the migration form allows.
  5. Check `e` before `len(payload)`.
- **Target:** `internal/history/query.go`, `internal/history/redaction_migration.go`, `internal/history/store.go`
- **Depends on:** —
- **Skills:** code-audit, code-perfection
- **Initial-review ref:** new

### SEC-024 — Release provenance and SBOMs are published unsigned; no build attestation

- **Severity:** low
- **Category:** build
- **Effort:** S
- **Locations:** `.github/workflows/release.yml:60-83`, `scripts/release-metadata.py:1-3`, `scripts/release-metadata.py:83-102`
- **Evidence:**
  - `scripts/release-metadata.py` emits per-binary CycloneDX SBOMs and "unsigned SLSA provenance" (docstring line 2). These are uploaded through the `twi_linux_*`/`twi_darwin_*` globs (release.yml:80-81).
  - There is no `actions/attest-build-provenance`, cosign or minisign step. `SHA256SUMS` comes from the same job, so it detects corruption, not tampering.
- **Problem:** Users and `install.sh` cannot verify that a binary was built by this repository's workflow from a given commit. A21 is partly done.
- **Recommendation:**
  1. In the `publish` job introduced by SEC-009, add `permissions: { contents: write, id-token: write, attestations: write }` and `actions/attest-build-provenance@<sha> # vX`, with `subject-path` covering `twi_*` binaries and `SHA256SUMS`.
  2. Document `gh attestation verify twi_linux_amd64 --repo worxbend/twi` in `docs/release.md`. Optionally add it to `install.sh` behind a flag.
  3. Make sure `scripts/verify-action-pins.py` covers the new action.
- **Target:** `.github/workflows/release.yml`
- **Depends on:** SEC-009
- **Skills:** security-and-hardening, github-actions-advanced
- **Initial-review ref:** PLAN.md §10 A21

### SEC-025 — Credential directory is the config directory; strict mode errors carry no remediation; one stray entry fails account listing

- **Severity:** low
- **Category:** ux
- **Effort:** S
- **Locations:** `internal/storage/credentials.go:127-135`, `internal/storage/credentials.go:657-693`, `internal/storage/accounts.go:26-32`, `internal/storage/accounts.go:52-87`
- **Evidence:**
  - `DefaultCredentialFilePath` is `<UserConfigDir>/twi/credentials.json`, the same directory as `config.toml`.
  - `ensureCredentialDirectory` rejects an existing directory that is not exactly 0700, with "insecure credential permissions: directory mode drwxr-xr-x" and no fix hint.
  - `ListNamedAccounts` returns a bare `ErrInsecureCredentialPermissions` for the first symlink or non-regular `*.json` entry (80-82), without naming it, and never checks entry modes.
- **Problem:** A user who created `~/.config/twi` by hand for `config.toml` (0755) cannot `twi login` until they guess to chmod. One stray file breaks `account list`. Credential and config lifecycles are coupled.
- **Recommendation:**
  1. Fix the messages first (cheap): wrap with `"%w: %s has mode %s; run: chmod 700 %s"` (shares the helper with SEC-006 step 5).
  2. In `ListNamedAccounts`, skip non-regular or symlink entries and collect them into a returned `skipped []string` (or log them). Validate each file with `privatefs.CheckFileInfo` (SEC-007).
  3. Optional, behind an ADR: move credentials to `<config>/twi/credentials/default.json` with `accounts/` beside it. Read the old path once, keeping explicit-only semantics.
- **Target:** `internal/storage/accounts.go`; `internal/storage/credential_file_plan.go`
- **Depends on:** SEC-006, SEC-007
- **Skills:** security-and-hardening, clean-code-guard
- **Initial-review ref:** new

### SEC-026 — Remote text embedded in OAuth errors without terminal sanitisation

- **Severity:** low
- **Category:** security
- **Effort:** S
- **Locations:** `internal/auth/oauth.go:496-506`, `internal/auth/oauth.go:512-518`, `internal/auth/oauth.go:537-556`, `internal/cli/login.go:422-431`
- **Evidence:**
  - `oauthResponseDetail` returns up to 4096 bytes of a non-JSON response body (555).
  - `oauthStatusError` concatenates it into the error. `oauthDeniedError` concatenates `callback.ErrorDescription`, a query parameter, but only after state validation (oauth.go:152-164).
  - `printLoginError` writes `redactor.Redact(err.Error())` to stderr. Neither path applies `textsafe`.
- **Problem:** Remote text (an HTML error page from an intercepting proxy, or a crafted description) can carry ESC/OSC sequences to the user's terminal. The impact is small, but it violates the "all remote text through textsafe" rule.
- **Recommendation:**
  1. Pin first: a test where an `httptest` token endpoint returns `"\x1b]0;x\x07bad"` with HTTP 400, and the error text contains no `\x1b`.
  2. In `oauthResponseDetail`, cap the detail at 256 runes and apply `textsafe.Display`. Apply `textsafe.Display` to `callback.Error`/`ErrorDescription` in `oauthDeniedError`. `textsafe` has no internal deps, so `auth → textsafe` creates no cycle.
  3. Alternatively, or additionally, sanitise centrally in `printLoginError` and the doctor printer, after redaction.
- **Target:** `internal/auth/oauth.go`; `internal/cli/login_output.go`
- **Depends on:** —
- **Skills:** security-and-hardening, code-audit
- **Initial-review ref:** PLAN.md §10 A18

## Rejected

- SEC-020 — Merged into SEC-008. Argv exposure of the OAuth state has no portable fix (`xdg-open` takes argv). Its only real consequence is the login-CSRF path, which is now described and handled in SEC-008.
