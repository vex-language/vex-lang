#!/usr/bin/env bash
# The soak's long-running lane on the build Mac (docs/design/soak.md,
# section 4): the three long-running programs for the whole soak, without
# restarts, with the Mac kept awake, then the plateau check of rule 5.
#
#   tools/soak/mac-lane.sh <vex> <hours> <out-folder>
#
# Memory is sampled every 5 minutes. The check compares each program's
# final 12 hours with its hours 12 to 24, windows of the same length (the
# soak's rule 5), and a breach is recorded in <out-folder>/records.jsonl
# for the ledger. Stop it at once with tools/soak/mac-lane.sh stop
# <out-folder>.
set -u
here=$(cd "$(dirname "$0")" && pwd)

if [ "${1:-}" = stop ]; then
	[ $# -eq 2 ] || { echo "usage: $0 stop <out-folder>" >&2; exit 2; }
	for f in "$2"/lane.pid "$2"/*.pid; do
		[ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null
	done
	echo "stopped; a stop for the owner is not a red, and the lane's clock restarts when it starts again"
	exit 0
fi

[ $# -eq 3 ] || { echo "usage: $0 <vex> <hours> <out-folder>" >&2; exit 2; }
vex=$1
hours=$2
out=$3
[ "$hours" -ge 48 ] || { echo "mac-lane: the 24-hour check needs at least 48 hours" >&2; exit 2; }
mkdir -p "$out"
echo $$ >"$out/lane.pid"
export SOAK_SAMPLE_SECONDS=300

# caffeinate -i keeps the Mac from sleeping while the programs run.
caffeinate -i "$here/longrun.sh" "$vex" $((hours * 3600)) "$out"
status=$?

tool=$out/soak-tool
(cd "$here/../.." && go build -o "$tool" ./tools/soak) || exit 2
if [ "$status" -ne 0 ]; then
	"$tool" note -workload long-running -lane long-running-mac -platform macos-arm64 \
		-test longrun -line "a long-running program failed or stopped early" \
		-excerpt "$out/status.txt" -out "$out/records.jsonl"
fi
"$tool" plateau -workload long-running -lane long-running-mac -platform macos-arm64 \
	-samples "$out/samples.csv" -early 12h:24h -late -12h: -bound 5 -out "$out/records.jsonl"
plateau=$?
rm -f "$out/lane.pid"
[ "$status" -eq 0 ] && [ "$plateau" -eq 0 ]
