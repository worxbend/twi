# Documentation

This directory is the product source of truth for `twi`. The README gives the fast path; these documents explain how to run, configure, debug, contribute, validate, and release the project without relying on tribal knowledge. [PLAN.md](../PLAN.md) is the original implementation plan, kept as history: where it and these documents differ, these documents and the code win. [cli.md](cli.md) and the `twi(1)` man page ([man/twi.1](man/twi.1)) are generated from the command help, so they always match the binary.

The [project website](https://worxbend.github.io/twi/) is a visual tour: screenshots, themes, and the fast install path. It is built from `site/` by `scripts/build-site.sh` and deployed by the Pages workflow.

## Start Here

| Audience | Read this | Purpose |
| --- | --- | --- |
| New user | [quickstart.md](quickstart.md) | Run mock chat, configure live Twitch chat, and learn the key bindings. |
| First live login | [register-twitch-app.md](register-twitch-app.md) | Register your own Twitch application, hand `twi` the client ID/secret, and learn the minimal config to start. |
| Operator | [config.md](config.md) and [auth.md](auth.md) | Understand config precedence, credential sources, login, token refresh, and redaction. |
| Headless automation | [automation.md](automation.md), [send-transports.md](send-transports.md), [operations.md](operations.md), [live-authorization.md](live-authorization.md), [cli.md](cli.md), and [man/twi.1](man/twi.1) | Send, read and record chat from scripts: output records, exit codes, send transports, recorder supervision, controlled live sessions, and every command and flag. |
| Something is wrong | [troubleshooting.md](troubleshooting.md) | Match a symptom to its cause and fix, with the `twi doctor` lines to check. |
| Docker user | [docker.md](docker.md) | Build and run the local container without baking secrets into the image. |
| Contributor | [../CONTRIBUTING.md](../CONTRIBUTING.md), [../CODE_OF_CONDUCT.md](../CODE_OF_CONDUCT.md), [development.md](development.md), [code-style.md](code-style.md), and [glossary.md](glossary.md) | Work safely in the codebase, run checks, preserve package boundaries, and use the project's terms. |
| UI contributor | [design-system.md](design-system.md) | Learn the token layer and component kit every surface styles from. |
| Security reviewer | [../SECURITY.md](../SECURITY.md) | Report credential-handling issues without exposing secrets. |
| Release owner | [release.md](release.md) and [manual-validation.md](manual-validation.md) | Run release packaging, record manual checks, and avoid unsupported claims. |
| Evidence | [automation-validation.md](automation-validation.md), [hosted-validation.md](hosted-validation.md), [ui-v2-validation.md](ui-v2-validation.md), [history-performance.md](history-performance.md), [history-benchmark.md](history-benchmark.md), and [tui-performance.md](tui-performance.md) | See what was validated where, and the measured history and TUI performance budgets. |
| Anyone upgrading | [../CHANGELOG.md](../CHANGELOG.md) | See what changed between releases, including behavior changes. |
| Product reviewer | [product/requirements.md](product/requirements.md), [product/backlog.md](product/backlog.md), and [product/risk-register.md](product/risk-register.md) | Review shipped behavior, planned scope, and known risks. |

## Current Support Boundary

`twi` targets Unix-like terminals and Docker. The release dry-run builds Linux and macOS binaries by default and rejects unsupported Windows targets. Saved credentials are Unix-only through the restrictive credential-file store. Non-Unix builds, if created manually, must use environment variables or a private flat config file and must keep saved credentials disabled.

## Architecture Records

The ADRs capture decisions that should not be re-litigated casually:

- [adr/README.md](adr/README.md) — how to read these, and where they no longer match the code
- [adr/0001-use-twitch-irc-for-mvp-chat-transport.md](adr/0001-use-twitch-irc-for-mvp-chat-transport.md)
- [adr/0002-wrap-helix-identity-and-asset-apis.md](adr/0002-wrap-helix-identity-and-asset-apis.md) (intent holds; the single-client mechanism was never built — see [adr/README.md](adr/README.md))
- [adr/0003-use-kitty-graphics-as-first-image-protocol.md](adr/0003-use-kitty-graphics-as-first-image-protocol.md) (superseded — Kitty graphics image rendering was removed)
- [adr/0004-normalize-chat-events-before-rendering.md](adr/0004-normalize-chat-events-before-rendering.md)
- [adr/0005-use-bounded-animation-scheduler.md](adr/0005-use-bounded-animation-scheduler.md)
- [adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md](adr/0006-pin-latest-stable-go-toolchain-and-module-tools.md)
- [adr/0007-automation-command-output-contract.md](adr/0007-automation-command-output-contract.md)
- [adr/0008-local-history-coverage-cursors.md](adr/0008-local-history-coverage-cursors.md)
- [adr/0009-acceptance-auth-transport-evolution.md](adr/0009-acceptance-auth-transport-evolution.md)
- [adr/0010-explicit-accounts-and-shared-live-runtime.md](adr/0010-explicit-accounts-and-shared-live-runtime.md)
- [adr/0011-bounded-contexts-and-layering.md](adr/0011-bounded-contexts-and-layering.md)
- [adr/0012-terminal-text-sanitisation.md](adr/0012-terminal-text-sanitisation.md)
- [adr/0013-private-file-policy.md](adr/0013-private-file-policy.md)

For the package-level map and runtime data flow, read [architecture.md](architecture.md).

## Quality Rules

The default quality gate is credential-free. It uses isolated config/cache directories and empty Twitch credential environment variables so checks do not depend on a developer's local account. Contributor-facing commands live in [../CONTRIBUTING.md](../CONTRIBUTING.md), and the deeper architecture/testing notes live in [development.md](development.md).

Docs must be honest about evidence. If a feature needs real Twitch credentials or Docker daemon access, record the check in [manual-validation.md](manual-validation.md) before making a support claim.
