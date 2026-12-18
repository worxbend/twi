#!/bin/sh
# modernc.org/sqlite supports only the modernc.org/libc version its own go.mod
# pins (https://gitlab.com/cznic/sqlite/-/issues/177); twi also keeps
# modernc.org/memory at sqlite's pin, because libc requires that same version.
# `go get -u ./...` or a bot that bumps either one alone still builds, so
# check the selected versions against the pins of the selected sqlite.
set -eu
repo_dir=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$repo_dir"
sqlite=$(go list -m -f '{{.Version}}' modernc.org/sqlite)
graph=$(go mod graph)
status=0
for mod in modernc.org/libc modernc.org/memory; do
  want=$(printf '%s\n' "$graph" | awk -v from="modernc.org/sqlite@$sqlite" -v to="$mod@" \
    '$1 == from && index($2, to) == 1 { print substr($2, length(to) + 1) }')
  have=$(go list -m -f '{{.Version}}' "$mod")
  if [ "$want" != "$have" ]; then
    echo "$mod $have differs from $want pinned by modernc.org/sqlite $sqlite" >&2
    status=1
  fi
done
if [ "$status" -eq 0 ]; then
  printf 'modernc.org/sqlite %s: libc and memory match its pins\n' "$sqlite"
fi
exit "$status"
