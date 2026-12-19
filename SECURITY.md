# Security Policy

`twi` handles Twitch OAuth tokens, refresh tokens, client secrets, callback values, private config files, credential files, and debug logs. Treat all of those as sensitive.

## Supported Versions

| Version | Supported |
| --- | --- |
| Latest release | Yes |
| `main` | Yes |
| Older releases | No |

Fixes land on `main` first. When a vulnerability is reachable in the latest release, in twi's own code, a module it links or the Go standard library it was built with, that release gets a patch release with the fix rather than waiting for the next minor release. [Release packaging](docs/release.md#supported-versions-and-security-patches) describes the patch release and the weekly scan of the published binary that finds such vulnerabilities.

## Supported Scope

Security fixes cover the documented Unix-like terminal and Docker support boundary. Saved credentials are supported only on Go `unix` builds through the restrictive credential-file store. Windows and other non-Unix saved-credential backends are not supported.

## Reporting Issues

Do not open a public issue, pull request, screenshot, terminal recording, or discussion that contains real credentials, callback URLs with codes, debug logs with private context, or private config files.

If you discover a secret leak or credential-handling bug:

1. Rotate any exposed Twitch token, refresh token, or client secret immediately.
2. Prepare a minimal reproduction that uses fake credential-shaped values.
3. Share only redacted logs and the exact command path that produced the unsafe output.

Report it privately through GitHub's private vulnerability reporting: open [Report a vulnerability](https://github.com/worxbend/twi/security/advisories/new) on the repository's Security tab. Only the maintainer sees the report, and the fix is coordinated in a draft security advisory. Do not open a public issue for a vulnerability.

## Debug Log Safety

Debug logs are opt-in and redacted, but they can still include usernames, channel names, hostnames, non-secret IDs, terminal details, and timing. Review logs before sharing them. Never attach a debug log that was captured while real credentials or private channels were active unless you have manually checked it.

## Maintainer Checklist

- Reproduce with fake credential values.
- Add a regression test that scans for the fake secret markers.
- Keep fixes narrowly scoped to the leaking path.
- Update [docs/troubleshooting.md](docs/troubleshooting.md), [docs/auth.md](docs/auth.md), or [docs/config.md](docs/config.md) if user guidance changes.
