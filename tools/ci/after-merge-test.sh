#!/bin/sh
# Checks tools/ci/after-merge.sh against a stand-in gh that plays a
# sequence of pull request states: the merged= it reports, its exit code
# and how many times it looks. A copy runs beside a stand-in post-merge.sh
# that records HEAD_SHA if it ever runs, which it must not: post-merge.sh
# runs in a job of its own, where HEAD_SHA would mean main's head.
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
# $STATE/pulls holds the commit's pull requests as JSON; $STATE/states one
# "merged state auto" line per poll, the last repeating.
cat >"$tmp/bin/gh" <<'GH'
#!/bin/sh
[ "$1" = api ] || { echo "unexpected gh $*" >&2; exit 2; }
path=$2
filter=.
[ "${3:-}" = --jq ] && filter=$4
case $path in
*/commits/*/pulls) jq -r "$filter" "$STATE/pulls" ;;
*/pulls/*)
	n=$(cat "$STATE/n" 2>/dev/null || echo 0)
	n=$((n + 1))
	echo "$n" >"$STATE/n"
	line=$(sed -n "${n}p" "$STATE/states")
	[ -n "$line" ] || line=$(tail -n 1 "$STATE/states")
	set -- $line
	jq -n --argjson m "$1" --arg s "$2" --argjson a "$3" '{merged: $m, state: $s, auto_merge: (if $a then {} else null end)}' | jq -r "$filter"
	;;
*) echo "unexpected path $path" >&2; exit 2 ;;
esac
GH
mkdir "$tmp/ci"
cp "$here/after-merge.sh" "$tmp/ci/after-merge.sh"
printf '#!/bin/sh\necho "${HEAD_SHA-unset}" >"$STATE/post"\n' >"$tmp/ci/post-merge.sh"
chmod +x "$tmp/bin/gh" "$tmp/ci/post-merge.sh"
failed=0
# check <description> <sha> <pulls JSON> <states> <want merged: true|false|-> <want exit> <want polls>
check() {
	rm -rf "$tmp/state"
	mkdir "$tmp/state"
	printf '%s' "$3" >"$tmp/state/pulls"
	printf '%b' "$4" >"$tmp/state/states"
	: >"$tmp/state/output"
	PATH="$tmp/bin:$PATH" STATE=$tmp/state REPO=o/r RUN_SHA=$2 HEAD_SHA=decoy TRIES=3 DELAY=0 GITHUB_OUTPUT=$tmp/state/output sh "$tmp/ci/after-merge.sh" >/dev/null 2>&1 &
	run=$!
	# A wait without its bound would never end; 10 s is far more than a
	# case needs.
	i=0
	while kill -0 "$run" 2>/dev/null && [ $i -lt 100 ]; do
		sleep 0.1
		i=$((i + 1))
	done
	if kill -0 "$run" 2>/dev/null; then
		kill "$run" 2>/dev/null
		wait "$run" 2>/dev/null
		echo "FAIL: $1: still waiting after 10 s"
		failed=1
		return
	fi
	wait "$run"
	code=$?
	got=$(sed -n 's/^merged=//p' "$tmp/state/output")
	[ -n "$got" ] || got=-
	polls=$(cat "$tmp/state/n" 2>/dev/null || echo 0)
	[ -f "$tmp/state/post" ] && { echo "FAIL: $1: post-merge.sh ran (HEAD_SHA $(cat "$tmp/state/post"))"; failed=1; }
	{ [ "$got" = "$5" ] && [ "$code" = "$6" ] && [ "$polls" = "$7" ]; } || { echo "FAIL: $1: $got exit $code after $polls polls, want $5 exit $6 after $7"; failed=1; }
}
sha=0123456789abcdef0123456789abcdef01234567
main='[{"number": 7, "base": {"ref": "main"}}]'
check "no pull request" $sha '[]' 'false open false\n' false 0 0
check "a pull request to another branch" $sha '[{"number": 7, "base": {"ref": "feature"}}]' 'false open true\n' false 0 0
check "no auto-merge" $sha "$main" 'false open false\n' false 0 1
check "auto-merge, merged on the third look" $sha "$main" 'false open true\nfalse open true\ntrue closed true\n' true 0 3
check "already merged" $sha "$main" 'true closed false\n' true 0 1
check "closed without merging" $sha "$main" 'false closed true\n' false 0 1
check "auto-merge that never merges gives up" $sha "$main" 'false open true\n' false 0 3
check "not a commit" 'x;rm -rf /' "$main" 'true closed false\n' - 2 0
# The dispatch job, which runs post-merge.sh, must not get HEAD_SHA: there
# it overrides main's head.
if ! ruby -ryaml -e '
	steps = YAML.load_file(ARGV[0])["jobs"]["dispatch"]["steps"]
	exit(steps.any? { |s| (s["env"] || {}).key?("HEAD_SHA") } ? 1 : 0)
' "$here/../../.github/workflows/post-merge-ci.yml"; then
	echo "FAIL: the dispatch job of post-merge-ci.yml sets HEAD_SHA"
	failed=1
fi
[ "$failed" = 0 ] && echo "after-merge.sh: all cases pass"
exit "$failed"
