#!/usr/bin/env bash
# Runs TestTurnsStarvedHolder (flake ledger row 62) on this Mac, which has
# efficiency cores that the arm64 CI machines lack, and appends a ledger
# record to <out-folder>/records.jsonl unless the test ran and passed: a
# failure, a skip or a test that doesn't exist yet all count as red. The
# output goes to <out-folder>/turns-starved.txt.
#
#   tools/soak/starved-holder.sh <soak tool> <out-folder>
#
# The test and everything it starts run in a process group of their own,
# named in <out-folder>/starved.pgid while they run, so that
# tools/soak/mac-lane.sh stop ends all of it, and records nothing then; caffeinate -i keeps the Mac
# awake, as an idle sleep would starve the test for the wrong reason.
set -u
[ $# -eq 2 ] || { echo "usage: $0 <soak tool> <out-folder>" >&2; exit 2; }
tool=$1
out=$2
here=$(cd "$(dirname "$0")" && pwd)
log=$out/turns-starved.txt
awake=()
command -v caffeinate >/dev/null 2>&1 && awake=(caffeinate -i)
# Job control puts the background job in a process group led by it.
set -m
(cd "$here/../.." && VEX_TURNS_STARVE=1 VEX_TURNS_STARVE_REQUIRED=1 exec ${awake[@]+"${awake[@]}"} go test -count=1 -v -run '^TestTurnsStarvedHolder$' ./tests) >"$log" 2>&1 &
job=$!
set +m
echo "$job" >"$out/starved.pgid"
wait "$job"
code=$?
rm -f "$out/starved.pgid"
# mac-lane.sh stop ended it: a stop for the owner is not a failure.
if [ -e "$out/stopped" ]; then
	echo "starved holder: stopped"
	exit 0
fi
if [ "$code" -eq 0 ] && grep -q -- '--- PASS: TestTurnsStarvedHolder ' "$log"; then
	echo "starved holder: passed"
	exit 0
fi
"$tool" note -workload long-running -lane long-running-mac -platform macos-arm64 \
	-test TestTurnsStarvedHolder -line "the starved write-turn holder test failed or didn't run (go test exit $code)" \
	-excerpt "$log" -out "$out/records.jsonl"
echo "starved holder: red (go test exit $code); see $log"
exit 1
