#!/usr/bin/env bash
# Ratchet on how often internal/app tests reach into shell internals
# (T-006, TEST-002). shellHarness in internal/app/harness_test.go replaces
# the patterns below, so the harness file itself is not counted. Each metric
# counts every occurrence of a fixed string:
#   updated_shellmodel_casts    .(shellModel)
#     a tea.Model cast back to shellModel by hand; mustShell is the one cast
#   active_channel_state_calls  activeChannelState(
#     channelState fields read directly
#   harness_model_reach         h.m.
#     a harness test reaching past the harness into a shellModel field or method
#   harness_channel_reach       h.channel(
#     a harness test holding a channelState to read or write its fields
#   harness_literals            &shellHarness{
#     a harness built by hand instead of by newHarness and its siblings
#
# Fails when a count rises above scripts/test-coupling-baseline.txt. When a
# count falls, it names the lower number to record, so the baseline only
# moves down.
#
# Usage: scripts/check-test-coupling.sh
# Exit status: 0 at or below the baseline, 1 above it, 2 on a setup error.
# Requires Bash 4.4 or newer and grep.
set -Eeuo pipefail
shopt -s inherit_errexit nullglob

readonly baseline_file=scripts/test-coupling-baseline.txt
readonly test_dir=internal/app
readonly harness_file=harness_test.go
readonly -a metric_names=(
  updated_shellmodel_casts
  active_channel_state_calls
  harness_model_reach
  harness_channel_reach
  harness_literals
)
declare -Ar metric_patterns=(
  [updated_shellmodel_casts]='.(shellModel)'
  [active_channel_state_calls]='activeChannelState('
  [harness_model_reach]='h.m.'
  [harness_channel_reach]='h.channel('
  [harness_literals]='&shellHarness{'
)

declare -A baseline=()
test_files=()
over_baseline=0

die() {
  printf 'check-test-coupling: %s\n' "$*" >&2
  exit 2
}

load_baseline() {
  [[ -r $baseline_file ]] || die "cannot read $baseline_file"
  local key value
  while IFS='=' read -r key value; do
    [[ -z $key || $key == \#* ]] && continue
    [[ -n ${metric_patterns[$key]+set} ]] || die "unknown entry '$key' in $baseline_file"
    [[ $value =~ ^(0|[1-9][0-9]*)$ ]] || die "entry $key in $baseline_file is not a count: '$value'"
    baseline[$key]=$value
  done <"$baseline_file"
}

collect_test_files() {
  local file
  for file in "$test_dir"/*_test.go; do
    [[ ${file##*/} == "$harness_file" ]] && continue
    test_files+=("$file")
  done
  ((${#test_files[@]} > 0)) || die "no test files under $test_dir"
}

# count_occurrences PATTERN prints how often the fixed string PATTERN occurs
# in the collected test files.
count_occurrences() {
  local pattern=$1 matches status=0
  matches=$(grep -ohF -- "$pattern" "${test_files[@]}") || status=$?
  # grep exits 1 for no match, which is a valid count of zero.
  ((status <= 1)) || die "grep failed while counting '$pattern'"
  local -a lines=()
  if [[ -n $matches ]]; then
    mapfile -t lines <<<"$matches"
  fi
  printf '%d\n' "${#lines[@]}"
}

check_metric() {
  local name=$1
  local pattern=${metric_patterns[$name]}
  [[ -n ${baseline[$name]+set} ]] || die "$baseline_file has no $name entry"
  local limit=${baseline[$name]} count
  count=$(count_occurrences "$pattern")
  if ((count > limit)); then
    printf 'FAIL %s: %d uses of %s, baseline %d. Drive the model through shellHarness (%s/%s) instead.\n' \
      "$name" "$count" "$pattern" "$limit" "$test_dir" "$harness_file" >&2
    over_baseline=1
  elif ((count < limit)); then
    printf 'ok   %s: %d, below baseline %d. Set %s=%d in %s.\n' \
      "$name" "$count" "$limit" "$name" "$count" "$baseline_file"
  else
    printf 'ok   %s: %d (baseline %d)\n' "$name" "$count" "$limit"
  fi
}

main() {
  cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
  load_baseline
  collect_test_files
  local name
  for name in "${metric_names[@]}"; do
    check_metric "$name"
  done
  exit "$over_baseline"
}

main "$@"
