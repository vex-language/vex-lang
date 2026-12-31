#!/usr/bin/env bash
# The soak's long-running lane on the build Mac (docs/design/soak.md,
# section 4): the three long-running programs for the whole soak, without
# restarts, with the Mac kept awake, then the plateau check of rule 5.
#
#   tools/soak/mac-lane.sh <vex> <hours> <out-folder>
#
# Memory is sampled every 5 minutes. The check compares each program's
# final 12 hours with its hours 12 to 24, windows of the same length (the
# soak's rule 5); a run of 24 to 47 hours, the rehearsal, compares its
# final 10 hours with hours 2 to 12 instead. After the check it runs the
# starved write-turn holder test (tools/soak/starved-holder.sh), which
# needs this Mac's efficiency cores. A breach is recorded in
# <out-folder>/records.jsonl, and the lane ends by giving its records to
# the ledger, which needs gh signed in; without it the lane fails and
# <out-folder>/ledger-pending.txt says what to run. Stop it at once with
# tools/soak/mac-lane.sh stop <out-folder>.
set -u
here=$(cd "$(dirname "$0")" && pwd)

if [ "${1:-}" = stop ]; then
	[ $# -eq 2 ] || { echo "usage: $0 stop <out-folder>" >&2; exit 2; }
	# Marks the stop first, so what it ends records no failure.
	: >"$2/stopped"
	for f in "$2"/lane.pid "$2"/*.pid; do
		[ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null
	done
	# A process group, such as the starved-holder test's, ends whole.
	for f in "$2"/*.pgid; do
		[ -f "$f" ] && kill -TERM -- "-$(cat "$f")" 2>/dev/null
	done
	echo "stopped; a stop for the owner is not a red, and the lane's clock restarts when it starts again"
	exit 0
fi

[ $# -eq 3 ] || { echo "usage: $0 <vex> <hours> <out-folder>" >&2; exit 2; }
vex=$1
hours=$2
out=$3
if [ "$hours" -ge 48 ]; then
	early=12h:24h late=-12h:
elif [ "$hours" -ge 24 ]; then
	early=2h:12h late=-10h:
else
	echo "mac-lane: the check needs at least 24 hours" >&2
	exit 2
fi
mkdir -p "$out"
rm -f "$out/stopped"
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
	-samples "$out/samples.csv" -early "$early" -late "$late" -bound 5 -out "$out/records.jsonl"
plateau=$?
# Row 62's starved-holder case runs only on real Apple silicon.
"$here/starved-holder.sh" "$tool" "$out"
starved=$?
rm -f "$out/lane.pid"
# The ledger exits 1 for reds, which the issues then hold, and 2 when it
# couldn't run.
ledger="cd $(cd "$here/../.." && pwd) && $tool ledger -records $out -known tools/soak/known.txt"
if command -v gh >/dev/null 2>&1 && gh auth status >/dev/null 2>&1; then
	(cd "$here/../.." && "$tool" ledger -records "$out" -known tools/soak/known.txt) | tee "$out/ledger.txt"
	[ "${PIPESTATUS[0]}" -le 1 ] || { echo "$ledger" >"$out/ledger-pending.txt"; exit 1; }
else
	echo "$ledger" >"$out/ledger-pending.txt"
	echo "mac-lane: gh isn't signed in, so the records didn't reach the ledger; run: $ledger" >&2
	exit 1
fi
[ "$status" -eq 0 ] && [ "$plateau" -eq 0 ] && [ "$starved" -eq 0 ]
