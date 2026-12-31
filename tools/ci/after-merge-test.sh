#!/bin/sh
# Checks tools/ci/after-merge.sh against a stand-in gh that plays a
# sequence of pull request states, and a stand-in post-merge script that
# records that it ran.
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
printf '#!/bin/sh\necho ran >"$STATE/post"\n' >"$tmp/post"
chmod +x "$tmp/bin/gh" "$tmp/post"
failed=0
# check <description> <sha> <pulls JSON> <states> <want: post|none> <want exit> <want polls>
check() {
	rm -rf "$tmp/state"
	mkdir "$tmp/state"
	printf '%s' "$3" >"$tmp/state/pulls"
	printf '%b' "$4" >"$tmp/state/states"
	PATH="$tmp/bin:$PATH" STATE=$tmp/state REPO=o/r HEAD_SHA=$2 TRIES=3 DELAY=0 POST_MERGE=$tmp/post sh "$here/after-merge.sh" >/dev/null 2>&1 &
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
	if [ -f "$tmp/state/post" ]; then got=post; else got=none; fi
	polls=$(cat "$tmp/state/n" 2>/dev/null || echo 0)
	{ [ "$got" = "$5" ] && [ "$code" = "$6" ] && [ "$polls" = "$7" ]; } || { echo "FAIL: $1: $got exit $code after $polls polls, want $5 exit $6 after $7"; failed=1; }
}
sha=0123456789abcdef0123456789abcdef01234567
main='[{"number": 7, "base": {"ref": "main"}}]'
check "no pull request" $sha '[]' 'false open false\n' none 0 0
check "a pull request to another branch" $sha '[{"number": 7, "base": {"ref": "feature"}}]' 'false open true\n' none 0 0
check "no auto-merge" $sha "$main" 'false open false\n' none 0 1
check "auto-merge, merged on the third look" $sha "$main" 'false open true\nfalse open true\ntrue closed true\n' post 0 3
check "already merged" $sha "$main" 'true closed false\n' post 0 1
check "closed without merging" $sha "$main" 'false closed true\n' none 0 1
check "auto-merge that never merges gives up" $sha "$main" 'false open true\n' none 0 3
check "not a commit" 'x;rm -rf /' "$main" 'true closed false\n' none 2 0
[ "$failed" = 0 ] && echo "after-merge.sh: all cases pass"
exit "$failed"
