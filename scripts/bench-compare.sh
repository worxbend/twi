#!/bin/sh
# Benchmark the working tree against an earlier commit, for the non-blocking
# perf-evidence CI job. Each side's test binaries are built once, the base
# side's in a temporary git worktree. The sides then run in alternating rounds,
# so runner noise falls on both alike, and benchstat compares the results.
#
# Usage: scripts/bench-compare.sh OUT_DIR [BASE]
#
# Writes OUT_DIR/head.txt and OUT_DIR/benchstat.txt. When BASE names a commit
# that is present here and builds, it also writes OUT_DIR/base.txt and
# OUT_DIR/base-commit, the full id of the commit measured; otherwise only the
# working tree runs and neither file exists. TWI_BENCH_ROUNDS (default 6) and
# TWI_BENCH_TIME (default 1s) set the number of rounds and -benchtime.
set -eu

# benchstat runs pinned through go run, so its modules stay out of go.mod.
benchstat=golang.org/x/perf/cmd/benchstat@v0.0.0-20261209194708-331cfee220ce
pattern='BenchmarkTUIWorkload|BenchmarkAppendBatch100'
packages='internal/app internal/history/sqlite'
rounds=${TWI_BENCH_ROUNDS:-6}
benchtime=${TWI_BENCH_TIME:-1s}

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
	echo "usage: scripts/bench-compare.sh OUT_DIR [BASE]" >&2
	exit 2
fi
base=${2:-}
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$1"
out=$(CDPATH='' cd -- "$1" && pwd)

work=$(mktemp -d "${TMPDIR:-/tmp}/twi-bench.XXXXXX")
tree=$work/base
cleanup() {
	if [ -d "$tree" ]; then
		git -C "$repo" worktree remove --force "$tree"
	fi
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

# build SIDE TREE: compile each package's test binary as $work/SIDE-N.test.
build() {
	n=0
	for pkg in $packages; do
		n=$((n + 1))
		(cd "$2" && go test -c -o "$work/$1-$n.test" "./$pkg") || return
	done
}

# run SIDE TREE: one round of the benchmarks, appended to OUT_DIR/SIDE.txt.
# Test binaries run from their package directory, as go test runs them.
run() {
	n=0
	for pkg in $packages; do
		n=$((n + 1))
		(cd "$2/$pkg" && GOMAXPROCS=2 "$work/$1-$n.test" -test.run '^$' \
			-test.bench "$pattern" -test.benchmem -test.benchtime="$benchtime") >>"$out/$1.txt"
	done
}

sides='head'
if [ -n "$base" ] && git -C "$repo" cat-file -e "$base^{commit}" 2>/dev/null; then
	git -C "$repo" worktree add --quiet --detach "$tree" "$base"
	if build base "$tree"; then
		sides='base head'
	else
		echo "bench-compare: $base does not build; benchmarking the working tree only" >&2
	fi
elif [ -n "$base" ]; then
	echo "bench-compare: $base is not a commit here; benchmarking the working tree only" >&2
fi
build head "$repo"

rm -f "$out/base.txt" "$out/base-commit" "$out/head.txt" "$out/benchstat.txt"
if [ "$sides" != head ]; then
	git -C "$tree" rev-parse HEAD >"$out/base-commit"
fi
i=0
while [ "$i" -lt "$rounds" ]; do
	i=$((i + 1))
	order=$sides
	if [ "$sides" != head ] && [ $((i % 2)) -eq 0 ]; then
		order='head base'
	fi
	for side in $order; do
		if [ "$side" = base ]; then
			run base "$tree"
		else
			run head "$repo"
		fi
	done
done

if [ "$sides" = head ]; then
	go run "$benchstat" head="$out/head.txt" >"$out/benchstat.txt"
else
	go run "$benchstat" base="$out/base.txt" head="$out/head.txt" >"$out/benchstat.txt"
fi
cat "$out/benchstat.txt"
