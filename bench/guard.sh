#!/bin/sh
# Performance regression guard: builds the benchmarks with a base compiler
# and a head compiler, counts the instructions each program executes and
# fails when the head runs a benchmark at least the threshold above the
# base. Instruction counts, unlike wall time, hardly move between runs on a
# shared machine. Each side builds its own checkout's benchmark sources.
#
# Counts come from `perf stat -e instructions:u` when the machine exposes
# the counter, otherwise from valgrind's cachegrind (-n runs per side, the
# median is compared). Sizes are reduced so each run takes seconds under
# valgrind.
#
# Usage: bench/guard.sh [--base dir] [--head dir] [-n runs]
#                       [--threshold percent] [--summary file] [name ...]
# Without --base it only prints the head's counts. The summary table is
# also appended to $GITHUB_STEP_SUMMARY when that is set.
set -eu

usage() {
	echo "Usage: bench/guard.sh [--base dir] [--head dir] [-n runs] [--threshold percent] [--summary file] [name ...]" >&2
	exit 2
}

# Prints the problem size the guard runs benchmark $1 with.
size_of() {
	case $1 in
	binary-trees) echo 14 ;;
	fannkuch) echo 9 ;;
	fib) echo 35 ;;
	generators) echo 1000000 ;;
	json) echo 20 ;;
	loops) echo 300 ;;
	mandelbrot) echo 1000 ;;
	maps) echo 200000 ;;
	nbody) echo 1000000 ;;
	sort) echo 300000 ;;
	spectral-norm) echo 1000 ;;
	strings) echo 300 ;;
	tasks) echo 17 ;;
	*) echo "" ;;
	esac
}

# Prints the threshold in percent that benchmark $1 fails at.
limit_of() {
	case $1 in
	*) echo "$threshold" ;;
	esac
}

self=$(cd "$(dirname "$0")" && pwd)
head_dir=$(dirname "$self")
base_dir=
runs=1
threshold=5
summary=${GITHUB_STEP_SUMMARY:-}

while [ $# -gt 0 ]; do
	case $1 in
	--base)
		[ $# -ge 2 ] || usage
		base_dir=$2
		shift 2
		;;
	--head)
		[ $# -ge 2 ] || usage
		head_dir=$2
		shift 2
		;;
	-n)
		[ $# -ge 2 ] || usage
		runs=$2
		shift 2
		;;
	--threshold)
		[ $# -ge 2 ] || usage
		threshold=$2
		shift 2
		;;
	--summary)
		[ $# -ge 2 ] || usage
		summary=$2
		shift 2
		;;
	--)
		shift
		break
		;;
	-*) usage ;;
	*) break ;;
	esac
done
case $runs in
'' | *[!0-9]* | 0)
	echo "guard: -n needs a number above 0" >&2
	exit 2
	;;
esac
head_dir=$(cd "$head_dir" && pwd)
[ -z "$base_dir" ] || base_dir=$(cd "$base_dir" && pwd)

if [ $# -eq 0 ]; then
	for dir in "$head_dir"/bench/*/; do
		[ -f "$dir/main.vx" ] && set -- "$@" "$(basename "$dir")"
	done
fi
for name in "$@"; do
	if [ -z "$(size_of "$name")" ]; then
		echo "guard: no size for '$name', add it to size_of in bench/guard.sh" >&2
		exit 2
	fi
done

# Chooses how instructions are counted.
if command -v perf >/dev/null 2>&1 && perf stat -x, -e instructions:u true 2>&1 | grep -q '^[0-9]'; then
	counter=perf
elif command -v valgrind >/dev/null 2>&1; then
	counter=cachegrind
else
	echo "guard: needs perf with a working instructions counter, or valgrind" >&2
	exit 2
fi
echo "Counting instructions with $counter" >&2

# Prints the instructions the program $1 executes with argument $2.
count() {
	case $counter in
	perf)
		perf stat -x, -e instructions:u -- "$1" "$2" 2>&1 >/dev/null |
			awk -F, '/instructions/ { print $1 }'
		;;
	cachegrind)
		valgrind --tool=cachegrind --cache-sim=no --cachegrind-out-file=/dev/null "$1" "$2" 2>&1 >/dev/null |
			awk '/ I +refs:/ { gsub(",", "", $NF); print $NF }'
		;;
	esac
}

work=$(mktemp -d "${TMPDIR:-/tmp}/vex-guard.XXXXXX")
trap 'rm -rf "$work"' EXIT

# Builds the compiler of checkout $1 and measures its benchmarks into
# $work/$2/<name>, one count per line. Benchmarks that fail to build or run
# get an empty file.
measure() {
	dir=$1
	side=$2
	mkdir -p "$work/$side"
	echo "Building the $side compiler" >&2
	"$dir/build.sh" >&2
	for name in $names; do
		out=$work/$side/$name
		: >"$out"
		if [ ! -f "$dir/bench/$name/main.vx" ]; then
			continue
		fi
		echo "Measuring $name on $side" >&2
		if ! "$dir/bin/vex" build "$dir/bench/$name/main.vx" -o "$work/$side/$name.bin" >/dev/null; then
			echo "guard: $name does not build on $side" >&2
			continue
		fi
		i=0
		while [ "$i" -lt "$runs" ]; do
			n=$(count "$work/$side/$name.bin" "$(size_of "$name")")
			if [ -z "$n" ]; then
				echo "guard: no count for $name on $side" >&2
				: >"$out"
				break
			fi
			echo "$n" >>"$out"
			i=$((i + 1))
		done
	done
}

names="$*"
if [ -n "$base_dir" ]; then
	measure "$base_dir" base
fi
measure "$head_dir" head

# Prints the median, then the spread in percent of the counts in file $1.
stats() {
	sort -n "$1" | awk '{ v[NR] = $1 } END {
		if (NR == 0) exit
		med = NR % 2 ? v[(NR + 1) / 2] : (v[NR / 2] + v[NR / 2 + 1]) / 2
		sp = v[1] > 0 ? (v[NR] - v[1]) * 100 / v[1] : 0
		printf "%d %.3f\n", med, sp
	}'
}

table=$work/table.md
fail=0
{
	if [ -n "$base_dir" ]; then
		echo "| Benchmark | Base instructions | Head instructions | Change | Spread (base / head) | Limit | Result |"
		echo "|---|---:|---:|---:|---:|---:|---|"
	else
		echo "| Benchmark | Instructions | Spread |"
		echo "|---|---:|---:|"
	fi
	for name in $names; do
		hs=$(stats "$work/head/$name")
		if [ -z "$hs" ]; then
			if [ -n "$base_dir" ]; then
				echo "| $name | - | - | - | - | - | FAIL: no count on head |"
			else
				echo "| $name | - | - |"
			fi
			fail=1
			continue
		fi
		h=${hs% *}
		hsp=${hs#* }
		if [ -z "$base_dir" ]; then
			echo "| $name | $h | $hsp% |"
			continue
		fi
		bs=$(stats "$work/base/$name")
		if [ -z "$bs" ]; then
			echo "| $name | - | $h | - | - | - | new, not compared |"
			continue
		fi
		b=${bs% *}
		bsp=${bs#* }
		lim=$(limit_of "$name")
		pct=$(echo "$b $h" | awk '{ printf "%.2f", ($2 - $1) * 100 / $1 }')
		if echo "$pct $lim" | awk '{ exit !($1 >= $2) }'; then
			res="FAIL: +$pct% >= $lim%"
			fail=1
		else
			res=ok
		fi
		echo "| $name | $b | $h | $pct% | $bsp% / $hsp% | $lim% | $res |"
	done
} >"$table"

cat "$table"
if [ -n "$summary" ]; then
	{
		echo "### Performance guard"
		echo
		echo "Instructions executed per benchmark ($counter, $runs run(s) per side, median)."
		echo
		cat "$table"
	} >>"$summary"
fi
if [ "$fail" -ne 0 ]; then
	echo "guard: performance regression" >&2
	exit 1
fi
