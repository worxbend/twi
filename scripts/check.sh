#!/bin/sh
# Run the credential-free gate the way CI does. Each stage is one job of
# .github/workflows/ci.yml; docs/development.md#tooling lists what each runs.
set -eu

usage() {
	cat <<'USAGE'
Usage: scripts/check.sh STAGE...

Stages:
  lint     toolchain, SQLite driver, action-pin, workflow-permission and site
           checks; go mod tidy, gofmt -s and go fix must change nothing; vet
           (also for GOOS=windows), staticcheck, its U1000 run without tests,
           deadcode, and whitespace errors in uncommitted changes
  test     unit tests in random order
  race     tests under the race detector
  vuln     govulncheck
  package  build the CLI, credential-free smoke commands, the release dry-run
           with its Docker image, the supervisor examples and the PTY test
  hooks    use the hooks in .githooks (git config core.hooksPath .githooks)
  all      lint test race vuln package

Every run uses fresh XDG config, cache and state directories and empty Twitch
credential variables, so no stage reads your own twi config or account.
USAGE
}

if [ "$#" -eq 0 ]; then
	usage >&2
	exit 2
fi
stages=
for arg in "$@"; do
	case $arg in
	-h | --help)
		usage
		exit 0
		;;
	all) stages="$stages lint test race vuln package" ;;
	lint | test | race | vuln | package | hooks) stages="$stages $arg" ;;
	*)
		echo "check.sh: unknown stage: $arg" >&2
		usage >&2
		exit 2
		;;
	esac
done

repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$repo"

# Go keeps its build cache and env file, and staticcheck its cache, under the
# XDG directories replaced below: pin them first so runs stay warm.
if [ "$(uname -s)" = Darwin ]; then
	user_cache=$HOME/Library/Caches
else
	user_cache=${XDG_CACHE_HOME:-$HOME/.cache}
fi
GOCACHE=$(go env GOCACHE)
GOENV=$(go env GOENV)
STATICCHECK_CACHE=${STATICCHECK_CACHE:-$user_cache/staticcheck}
export GOCACHE GOENV STATICCHECK_CACHE

work=$(mktemp -d "${TMPDIR:-/tmp}/twi-check.XXXXXX")
current=
finish() {
	status=$?
	rm -rf "$work"
	if [ "$status" -ne 0 ] && [ -n "$current" ]; then
		echo "check.sh: stage $current failed" >&2
	fi
	exit "$status"
}
trap finish EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

export TERM=xterm-256color
export XDG_CONFIG_HOME="$work/config" XDG_CACHE_HOME="$work/cache" XDG_STATE_HOME="$work/state"
mkdir -p "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_STATE_HOME"
export TWI_TWITCH_USERNAME='' TWI_TWITCH_OAUTH_TOKEN='' TWI_TWITCH_REFRESH_TOKEN=''
export TWI_TWITCH_CLIENT_ID='' TWI_TWITCH_CLIENT_SECRET=''
export TWITCH_USERNAME='' TWITCH_ACCESS_TOKEN='' TWITCH_REFRESH_TOKEN=''
export TWITCH_CLIENT_ID='' TWITCH_CLIENT_SECRET=''

# no_output CMD...: fail when CMD fails or prints anything.
no_output() {
	out=$("$@") || {
		printf '%s\n' "$out"
		echo "check.sh: $* failed" >&2
		return 1
	}
	if [ -n "$out" ]; then
		printf '%s\n' "$out"
		echo "check.sh: $* must print nothing" >&2
		return 1
	fi
}

# gofmt_sources: gofmt -s -l over the Go files git tracks or would add, so
# git-ignored directories such as .gomodcache/ and tmp/, which gofmt would
# walk, stay out. A tracked file deleted from the working tree is skipped.
gofmt_sources() {
	git ls-files -z --cached --others --exclude-standard -- '*.go' >"$work/go-files" || return
	xargs -0 sh -c 'for f do [ ! -e "$f" ] || printf "%s\0" "$f"; done' sh <"$work/go-files" |
		xargs -0 gofmt -s -l
}

stage_lint() {
	scripts/check-toolchain.sh
	scripts/check-sqlite-libc.sh
	python3 scripts/verify-action-pins.py
	python3 scripts/check-workflow-permissions.py
	python3 scripts/check-site.py site/index.html
	node scripts/walkthrough_pressed_test.js
	go mod tidy -diff
	no_output gofmt_sources
	no_output go fix -diff ./...
	go vet ./...
	GOOS=windows GOARCH=amd64 go vet ./...
	go tool staticcheck ./...
	go tool staticcheck -tests=false -checks U1000 ./...
	no_output go tool deadcode -test ./...
	git diff --check HEAD
}

# -count=1: a build cache restored from another run must not replay results.
stage_test() {
	go test -count=1 -shuffle=on ./...
}

stage_race() {
	go test -count=1 -race ./...
}

stage_vuln() {
	go tool govulncheck ./...
}

stage_package() {
	bin=$work/twi
	go build -o "$bin" ./cmd/twi
	"$bin" version
	"$bin" completion bash >/dev/null
	"$bin" produce -t example -m "validation message" --dry-run
	"$bin" consume --help >/dev/null
	"$bin" record --help >/dev/null
	"$bin" --help >/dev/null
	"$bin" chat --mock --channel example </dev/null >/dev/null
	"$bin" chat --mock --channel one --channel two </dev/null >/dev/null
	"$bin" doctor
	"$bin" config show
	scripts/release-dry-run.sh --out "$work/release"
	python3 scripts/operations/validate-supervisors.py
	python3 scripts/test-tui-pty.py "$bin"
}

stage_hooks() {
	git config core.hooksPath .githooks
	echo "check.sh: git now runs the hooks in .githooks"
}

go version
for current in $stages; do
	printf '==> %s\n' "$current"
	"stage_$current"
done
current=
printf 'check.sh: passed:%s\n' "$stages"
