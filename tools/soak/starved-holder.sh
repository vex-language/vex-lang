#!/bin/sh
# Runs TestTurnsStarvedHolder (flake ledger row 62) on this Mac, which has
# efficiency cores that the arm64 CI machines lack, and appends a ledger
# record to <out-folder>/records.jsonl unless the test ran and passed: a
# failure, a skip or a test that doesn't exist yet all count as red. The
# output goes to <out-folder>/turns-starved.txt.
#
#   tools/soak/starved-holder.sh <soak tool> <out-folder>
set -u
[ $# -eq 2 ] || { echo "usage: $0 <soak tool> <out-folder>" >&2; exit 2; }
tool=$1
out=$2
here=$(cd "$(dirname "$0")" && pwd)
log=$out/turns-starved.txt
(cd "$here/../.." && VEX_TURNS_STARVE=1 VEX_TURNS_STARVE_REQUIRED=1 go test -count=1 -v -run '^TestTurnsStarvedHolder$' ./tests) >"$log" 2>&1
code=$?
if [ "$code" -eq 0 ] && grep -q -- '--- PASS: TestTurnsStarvedHolder ' "$log"; then
	echo "starved holder: passed"
	exit 0
fi
"$tool" note -workload long-running -lane long-running-mac -platform macos-arm64 \
	-test TestTurnsStarvedHolder -line "the starved write-turn holder test failed or didn't run (go test exit $code)" \
	-excerpt "$log" -out "$out/records.jsonl"
echo "starved holder: red (go test exit $code); see $log"
exit 1
