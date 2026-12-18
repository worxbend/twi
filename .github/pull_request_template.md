## What and why

<!-- One behaviour, documentation or test change, and the reason for it. -->

## Verification

<!-- The commands you ran, such as scripts/check.sh all, and any manual
checks recorded in docs/manual-validation.md. -->

## Checklist

From [CONTRIBUTING.md](https://github.com/worxbend/twi/blob/main/CONTRIBUTING.md#pull-request-checklist):

- [ ] The change is scoped to one behavior or documentation improvement.
- [ ] Tests cover the changed behavior or the manual evidence explains why automation is not possible.
- [ ] `go fmt`, relevant `go test`, and `git diff --check` pass.
- [ ] New docs link to related docs with relative `.md` paths.
- [ ] README, docs, and code comments do not overclaim Windows, credentialed Twitch, or Docker support.
- [ ] No real secrets appear in commits, logs, fixtures, screenshots, or copied output.
