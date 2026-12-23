#!/usr/bin/env bash
# Repeats one soak workload until its time is up (docs/design/soak.md,
# section 4) and records every failure.
#
#   tools/soak/round.sh <workload> <lane> <minutes> <out-folder> <command...>
#
# The command is a go test command line; -json is added after `go test`.
# In it, {seed} becomes the round's seed: SOAK_SEED_BASE (default the run
# id, else the time) times 1000 plus the round number, so every round of
# the week tests new inputs and each seed can be run again. Each round's
# output is kept in <out-folder>/round-<n>.json until it passes; a round
# that fails keeps it and appends its failures to
# <out-folder>/records.jsonl. A round isn't started with less than a tenth
# of the time left, or less than one and a half times the longest round so
# far, so a job of rounds hours long isn't cut off mid-round; go test's own
# -timeout bounds each round. After 3 failing rounds in a
# row the loop stops, since the failure is recorded and more rounds would
# only repeat it. Exits 1 if any round failed.
set -u
[ $# -ge 5 ] || { echo "usage: $0 <workload> <lane> <minutes> <out-folder> <command...>" >&2; exit 2; }
workload=$1 lane=$2 minutes=$3 out=$4
shift 4
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
base=${SOAK_SEED_BASE:-${GITHUB_RUN_ID:-$(date +%s)}}
platform=${SOAK_PLATFORM:-$(uname -s)-$(uname -m)}
tool=$out/soak-tool
(cd "$here/../.." && go build -o "$tool" ./tools/soak) || { echo "round: can't build tools/soak" >&2; exit 2; }

start=$(date +%s)
end=$((start + minutes * 60))
round=0
failed=0
run_of_fails=0
longest=0
summary=$out/summary.txt
: >"$summary"
while :; do
	now=$(date +%s)
	left=$((end - now))
	[ "$left" -gt $((minutes * 6)) ] || break
	[ "$left" -gt $((longest * 3 / 2)) ] || break
	round=$((round + 1))
	seed=$((base * 1000 + round))
	args=()
	json=
	for a in "$@"; do
		a=${a//\{seed\}/$seed}
		args+=("$a")
		if [ -z "$json" ] && [ "$a" = test ] && [ "${#args[@]}" -ge 2 ] && [ "${args[${#args[@]} - 2]}" = go ]; then
			args+=(-json)
			json=1
		fi
	done
	[ -n "$json" ] || { echo "round: the command must be a go test command" >&2; exit 2; }
	log=$out/round-$round.json
	echo "== round $round, seed $seed, $((left / 60)) min left: ${args[*]}"
	"${args[@]}" >"$log" 2>&1
	status=$?
	took=$(($(date +%s) - now))
	[ "$took" -gt "$longest" ] && longest=$took
	if [ "$status" -eq 0 ]; then
		echo "round $round: pass in ${took}s" | tee -a "$summary"
		rm -f "$log"
		run_of_fails=0
		continue
	fi
	failed=1
	"$tool" record -workload "$workload" -lane "$lane" -platform "$platform" -round "$round" \
		-seed "$seed" -exit "$status" -log "$log" -out "$out/records.jsonl"
	echo "round $round: FAIL (exit $status) in ${took}s, seed $seed" | tee -a "$summary"
	run_of_fails=$((run_of_fails + 1))
	if [ "$run_of_fails" -ge 3 ]; then
		echo "round: 3 failing rounds in a row; stopping" | tee -a "$summary"
		break
	fi
done
echo "$workload on $lane: $round round(s) in $((($(date +%s) - start) / 60)) min, failed: $failed" | tee -a "$summary"
exit "$failed"
