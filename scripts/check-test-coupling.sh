#!/usr/bin/env bash
# Ratchet on how often internal/app tests reach into shell internals
# (T-006, TEST-002). shellHarness in internal/app/harness_test.go replaces
# the patterns below, so the harness file itself is not counted. Each metric
# counts every occurrence of a fixed string (F) or an extended regex (E):
#   updated_shellmodel_casts     F .(shellModel)
#     a tea.Model cast back to shellModel by hand; mustShell is the one cast
#   active_channel_state_calls   F activeChannelState(
#     channelState fields read directly
#   harness_model_reach          E \b[[:alnum:]_]+\.m\b
#     a harness test reaching past the harness into its shellModel, by any
#     harness variable name: a field or method (h.m.focus), or the whole
#     model passed to package internals (&h.m, h.m)
#   harness_channel_reach        F h.channel(
#     a harness test holding a channelState to read or write its fields
#   harness_literals             F &shellHarness{
#     a harness built by hand instead of by newHarness and its siblings
#   direct_model_constructions   E \b(newMockModel|newMockModelWithClock|newLiveModelWithClock|newLiveModelWithClockAndOptions)\(
#     a shellModel built by hand instead of through shellHarness; the two
#     helper definitions in helpers_test.go count as a constant
#
# Fails when a count differs from scripts/test-coupling-baseline.txt: above
# it, the change adds coupling; below it, the change must record the lower
# count it earned, so the baseline only moves down and freed headroom cannot
# be spent silently by a later change.
#
# Usage: scripts/check-test-coupling.sh
# Exit status: 0 when every count equals its baseline, 1 when any count is
# above or below it, 2 on a setup error.
# Requires Bash 4.4 or newer and a grep whose extended regexes support \b,
# such as GNU grep.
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
  direct_model_constructions
)
declare -Ar metric_patterns=(
  [updated_shellmodel_casts]='.(shellModel)'
  [active_channel_state_calls]='activeChannelState('
  [harness_model_reach]='\b[[:alnum:]_]+\.m\b'
  [harness_channel_reach]='h.channel('
  [harness_literals]='&shellHarness{'
  [direct_model_constructions]='\b(newMockModel|newMockModelWithClock|newLiveModelWithClock|newLiveModelWithClockAndOptions)\('
)
# metric_modes holds the grep pattern syntax of each metric: F for a fixed
# string, E for an extended regex.
declare -Ar metric_modes=(
  [updated_shellmodel_casts]=F
  [active_channel_state_calls]=F
  [harness_model_reach]=E
  [harness_channel_reach]=F
  [harness_literals]=F
  [direct_model_constructions]=E
)

declare -A baseline=()
test_files=()
off_baseline=0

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

# count_occurrences MODE PATTERN prints how often PATTERN occurs in the
# collected test files. MODE is F for a fixed string, E for an extended regex.
count_occurrences() {
  local mode=$1 pattern=$2 matches status=0
  [[ $mode == [FE] ]] || die "unknown pattern mode '$mode' for '$pattern'"
  matches=$(grep "-oh$mode" -- "$pattern" "${test_files[@]}") || status=$?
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
  count=$(count_occurrences "${metric_modes[$name]}" "$pattern")
  if ((count > limit)); then
    printf 'FAIL %s: %d uses of %s, baseline %d. Drive the model through shellHarness (%s/%s) instead.\n' \
      "$name" "$count" "$pattern" "$limit" "$test_dir" "$harness_file" >&2
    off_baseline=1
  elif ((count < limit)); then
    printf 'FAIL %s: %d, below baseline %d. Set %s=%d in %s.\n' \
      "$name" "$count" "$limit" "$name" "$count" "$baseline_file" >&2
    off_baseline=1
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
  exit "$off_baseline"
}

main "$@"
