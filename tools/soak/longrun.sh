#!/usr/bin/env bash
# Runs the soak's three long-running programs side by side for a number of
# seconds (0: until stopped) and records their memory for the plateau
# check (docs/design/soak.md, rule 5).
#
#   tools/soak/longrun.sh <vex> <seconds> <out-folder>
#
# Each program prints "sample <heapBytes> <liveBytes> <work>" every
# SOAK_SAMPLE_SECONDS (default 300), and right after it, between rounds and
# after a collection, "quiet ..." with the same fields; at each line this
# script also reads the process's resident memory (private bytes on
# Windows) and appends to <out-folder>/samples.csv the lines
# "unix,program,metric,value" with the metrics mem_kb, heap_bytes and
# live_bytes, or mem_kb.quiet, heap_bytes.quiet and live_bytes.quiet. Each program's output goes to
# <out-folder>/<program>.log. Exits non-zero if a program fails or stops
# before its time.
set -u
[ $# -eq 3 ] || { echo "usage: $0 <vex> <seconds> <out-folder>" >&2; exit 2; }
vex=$1
seconds=$2
out=$3
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out/bin" "$out/data"
out=$(cd "$out" && pwd)
export SOAK_SECONDS=$seconds
export SOAK_SAMPLE_SECONDS=${SOAK_SAMPLE_SECONDS:-300}
export SOAK_DIR=$out/data

exe=
windows=
case $(uname -s) in
MINGW* | MSYS* | CYGWIN*) exe=.exe windows=1 ;;
esac

programs="net_load isolates_churn store_churn"
for p in $programs; do
	"$vex" build "$here/programs/$p.vx" -o "$out/bin/$p$exe" || { echo "longrun: $p doesn't build" >&2; exit 1; }
done

# Prints the memory of process $1 in KB: RSS, or private bytes on Windows.
mem_kb() {
	if [ -n "$windows" ]; then
		winpid=$(cat "/proc/$1/winpid" 2>/dev/null) || return 1
		powershell.exe -NoProfile -Command "[int64]((Get-Process -Id $winpid).PrivateMemorySize64 / 1024)" | tr -d '\r'
	else
		ps -o rss= -p "$1" | tr -d ' '
	fi
}

# Runs program $1 and turns its sample lines into CSV rows.
watch() {
	p=$1
	"$out/bin/$p$exe" >"$out/$p.log" 2>&1 &
	pid=$!
	echo "$pid" >"$out/$p.pid"
	tail -n +1 -F "$out/$p.log" 2>/dev/null | while read -r word heap live _; do
		case $word in
		sample) suffix= ;;
		quiet) suffix=.quiet ;;
		*) continue ;;
		esac
		now=$(date +%s)
		# The last sample can come after the program has exited.
		kb=$(mem_kb "$pid") || continue
		[ -n "$kb" ] || continue
		printf '%s,%s,mem_kb%s,%s\n%s,%s,heap_bytes%s,%s\n%s,%s,live_bytes%s,%s\n' \
			"$now" "$p" "$suffix" "$kb" "$now" "$p" "$suffix" "$heap" "$now" "$p" "$suffix" "$live" >>"$out/samples.csv"
	done &
	tailer=$!
	wait "$pid"
	status=$?
	sleep 1
	kill "$tailer" 2>/dev/null
	echo "longrun: $p exited $status" | tee -a "$out/status.txt"
	return "$status"
}

start=$(date +%s)
pids=
for p in $programs; do
	watch "$p" &
	pids="$pids $!"
done
failed=0
for pid in $pids; do
	wait "$pid" || failed=1
done
elapsed=$(($(date +%s) - start))
if [ "$seconds" -gt 0 ] && [ "$elapsed" -lt "$seconds" ]; then
	echo "longrun: stopped after ${elapsed}s, before its ${seconds}s" | tee -a "$out/status.txt"
	failed=1
fi
exit "$failed"
