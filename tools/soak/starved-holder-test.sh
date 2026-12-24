#!/bin/sh
# Checks tools/soak/starved-holder.sh against a stand-in go and soak tool:
# only a run with "--- PASS: TestTurnsStarvedHolder" and exit 0 adds no
# record.
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
# The stand-in go prints $GO_OUT and exits $GO_CODE, after checking that
# the variables the test needs are set. With $GO_HANG set it starts a
# burner, writes both process IDs there and waits, as a long test would.
cat >"$tmp/bin/go" <<'GO'
#!/bin/sh
[ "$VEX_TURNS_STARVE" = 1 ] && [ "$VEX_TURNS_STARVE_REQUIRED" = 1 ] || { echo "starve variables not set"; exit 3; }
if [ -n "${GO_HANG:-}" ]; then
	sleep 300 &
	echo "$$ $!" >"$GO_HANG"
	wait
fi
printf '%b' "$GO_OUT"
exit "$GO_CODE"
GO
# The stand-in soak tool appends its -test to the -out file.
cat >"$tmp/tool" <<'TOOL'
#!/bin/sh
test= out=
while [ $# -gt 0 ]; do
	case $1 in -test) test=$2; shift ;; -out) out=$2; shift ;; esac
	shift
done
echo "$test" >>"$out"
TOOL
chmod +x "$tmp/bin/go" "$tmp/tool"
failed=0
# check <description> <go output> <go exit> <want: record|none>
check() {
	out=$tmp/out
	rm -rf "$out"
	mkdir -p "$out"
	PATH="$tmp/bin:$PATH" GO_OUT=$2 GO_CODE=$3 bash "$here/starved-holder.sh" "$tmp/tool" "$out" >/dev/null 2>&1
	if [ -s "$out/records.jsonl" ]; then got=record; else got=none; fi
	[ "$got" = "$4" ] || { echo "FAIL: $1: $got, want $4"; failed=1; }
}
check "passed" '=== RUN   TestTurnsStarvedHolder\n--- PASS: TestTurnsStarvedHolder (3.2s)\nPASS\nok  tests\n' 0 none
check "failed" '=== RUN   TestTurnsStarvedHolder\n--- FAIL: TestTurnsStarvedHolder (9.1s)\nFAIL\n' 1 record
check "skipped" '=== RUN   TestTurnsStarvedHolder\n--- SKIP: TestTurnsStarvedHolder (0.0s)\nPASS\nok  tests\n' 0 record
check "no such test yet" 'testing: warning: no tests to run\nPASS\nok  tests\n' 0 record
check "build failed" '# tests\nsyntax error\nFAIL tests [build failed]\n' 1 record
# mac-lane.sh stop during the step ends the test and what it started.
out=$tmp/out
rm -rf "$out"
mkdir -p "$out"
PATH="$tmp/bin:$PATH" GO_OUT= GO_CODE=0 GO_HANG=$tmp/pids bash "$here/starved-holder.sh" "$tmp/tool" "$out" >/dev/null 2>&1 &
step=$!
i=0
while { [ ! -s "$tmp/pids" ] || [ ! -f "$out/starved.pgid" ]; } && [ $i -lt 100 ]; do
	sleep 0.1
	i=$((i + 1))
done
if [ ! -s "$tmp/pids" ]; then
	echo "FAIL: stop: the stand-in test never started"
	failed=1
else
	bash "$here/mac-lane.sh" stop "$out" >/dev/null
	# Up to 5 s for the step to end: a stop that missed the test would
	# otherwise leave this waiting out the stand-in's 300 s, by when the
	# processes would be gone anyway.
	i=0
	while kill -0 "$step" 2>/dev/null && [ $i -lt 50 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	sleep 0.5
	for pid in $(cat "$tmp/pids"); do
		if kill -0 "$pid" 2>/dev/null; then
			echo "FAIL: stop: process $pid is still running"
			kill -9 "$pid" 2>/dev/null
			failed=1
		fi
	done
	kill "$step" 2>/dev/null
	[ -s "$out/records.jsonl" ] || { echo "FAIL: stop: a stopped test left no record"; failed=1; }
fi
[ "$failed" = 0 ] && echo "starved-holder.sh: all cases pass"
exit "$failed"
