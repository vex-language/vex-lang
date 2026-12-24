#!/bin/sh
# Checks tools/ci/post-merge.sh's decisions against a stand-in gh that
# answers from made-up state, with DRY.
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
# The stand-in reads the state from files in $STATE: head_runs (events of
# runs on the head), main_runs (head_sha of main runs, newest first) and
# files (paths changed since the newest of them), with compare_fails
# present making the compare fail, and head_branch (default main) for the
# runs, and runs the --jq filter on JSON built from them.
cat >"$tmp/bin/gh" <<'GH'
#!/bin/sh
[ "$1" = api ] || { echo "unexpected gh $*" >&2; exit 2; }
path=$2
shift 2
filter=.
[ "${1:-}" = --jq ] && filter=$2
case $path in
*/commits/main) json='{"sha": "headsha"}' ;;
*head_sha=*) json=$(jq -R -s --arg b "$(cat "$STATE/head_branch")" 'split("\n") | map(select(. != "") | {event: ., head_sha: "headsha", head_branch: $b}) | {workflow_runs: .}' "$STATE/head_runs") ;;
*branch=main*) json=$(jq -R -s 'split("\n") | map(select(. != "") | {event: "push", head_sha: ., head_branch: "main"}) | {workflow_runs: .}' "$STATE/main_runs") ;;
*/compare/*)
	[ -e "$STATE/compare_fails" ] && { echo "gh: HTTP 502" >&2; exit 1; }
	json=$(jq -R -s 'split("\n") | map(select(. != "") | {filename: .}) | {files: .}' "$STATE/files")
	;;
*) echo "unexpected path $path" >&2; exit 2 ;;
esac
printf '%s' "$json" | jq -r "$filter"
GH
chmod +x "$tmp/bin/gh"
failed=0
# check <description> <head run events> <main run shas> <changed files> <dispatch: yes|no>
check() {
	rm -rf "$tmp/state"
	mkdir -p "$tmp/state"
	printf '%s' "${BRANCH:-main}" >"$tmp/state/head_branch"
	[ -n "${COMPARE_FAILS:-}" ] && : >"$tmp/state/compare_fails"
	printf '%b' "$2" >"$tmp/state/head_runs"
	printf '%b' "$3" >"$tmp/state/main_runs"
	printf '%b' "$4" >"$tmp/state/files"
	out=$(PATH="$tmp/bin:$PATH" STATE=$tmp/state REPO=o/r DRY=1 sh "$here/post-merge.sh" 2>&1)
	code=$?
	if printf '%s' "$out" | grep -q "would run: gh workflow run ci.yml"; then got=yes; else got=no; fi
	{ [ "$code" = 0 ] && [ "$got" = "$5" ]; } || { echo "FAIL: $1: dispatch $got (exit $code), want $5"; echo "$out"; failed=1; }
}
check "head has a push run, code changed since an older run" 'push\n' 'older\n' 'compiler/cc/cc.go\n' no
check "head has a dispatched run, code changed since an older run" 'workflow_dispatch\n' 'older\n' 'compiler/cc/cc.go\n' no
check "head has only a pull request run" 'pull_request\n' 'older\n' 'compiler/cc/cc.go\n' yes
check "no run, code changed" '' 'older\n' 'compiler/cc/cc.go\n' yes
check "no run, only docs changed" '' 'older\n' 'docs/guide.md\nREADME.md\n' no
check "no run, docs and SYNTAX changed" '' 'older\n' 'docs/guide.md\ndocs/SYNTAX.md\n' yes
check "no run, a workflow changed" '' 'older\n' '.github/workflows/ci.yml\n' yes
check "no run on main ever" '' '' '' yes
# The compare API stops at 300 files; that many counts as code.
files=$(i=0; while [ $i -lt 300 ]; do printf 'docs/f%d.md\\n' $i; i=$((i + 1)); done)
check "no run, 300 changed files" '' 'older\n' "$files" yes
check "no run, the compare lists no files" '' 'older\n' '' yes
BRANCH=feature/x check "head's push run is another branch's" 'push\n' 'older\n' 'compiler/cc/cc.go\n' yes
# A failed compare must never read as "nothing to do": the script fails
# (or dispatches).
rm -rf "$tmp/state"; mkdir -p "$tmp/state"
printf 'main' >"$tmp/state/head_branch"; : >"$tmp/state/head_runs"; printf 'older\n' >"$tmp/state/main_runs"; : >"$tmp/state/files"; : >"$tmp/state/compare_fails"
out=$(PATH="$tmp/bin:$PATH" STATE=$tmp/state REPO=o/r DRY=1 sh "$here/post-merge.sh" 2>&1)
code=$?
if printf '%s' "$out" | grep -q "nothing to do" || { [ "$code" = 0 ] && ! printf '%s' "$out" | grep -q "would run:"; }; then
	echo "FAIL: a failed compare: exit $code and no dispatch"; echo "$out"; failed=1
fi
[ "$failed" = 0 ] && echo "post-merge.sh: all cases pass"
exit "$failed"
