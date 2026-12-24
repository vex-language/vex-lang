#!/bin/sh
# Checks tools/soak/starved-holder.sh against a stand-in go and soak tool:
# only a run with "--- PASS: TestTurnsStarvedHolder" and exit 0 adds no
# record.
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
# The stand-in go prints $GO_OUT and exits $GO_CODE, after checking that
# the variables the test needs are set.
cat >"$tmp/bin/go" <<'GO'
#!/bin/sh
[ "$VEX_TURNS_STARVE" = 1 ] && [ "$VEX_TURNS_STARVE_REQUIRED" = 1 ] || { echo "starve variables not set"; exit 3; }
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
	PATH="$tmp/bin:$PATH" GO_OUT=$2 GO_CODE=$3 sh "$here/starved-holder.sh" "$tmp/tool" "$out" >/dev/null 2>&1
	if [ -s "$out/records.jsonl" ]; then got=record; else got=none; fi
	[ "$got" = "$4" ] || { echo "FAIL: $1: $got, want $4"; failed=1; }
}
check "passed" '=== RUN   TestTurnsStarvedHolder\n--- PASS: TestTurnsStarvedHolder (3.2s)\nPASS\nok  tests\n' 0 none
check "failed" '=== RUN   TestTurnsStarvedHolder\n--- FAIL: TestTurnsStarvedHolder (9.1s)\nFAIL\n' 1 record
check "skipped" '=== RUN   TestTurnsStarvedHolder\n--- SKIP: TestTurnsStarvedHolder (0.0s)\nPASS\nok  tests\n' 0 record
check "no such test yet" 'testing: warning: no tests to run\nPASS\nok  tests\n' 0 record
check "build failed" '# tests\nsyntax error\nFAIL tests [build failed]\n' 1 record
[ "$failed" = 0 ] && echo "starved-holder.sh: all cases pass"
exit "$failed"
