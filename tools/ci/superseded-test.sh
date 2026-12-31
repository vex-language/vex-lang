#!/bin/sh
# Checks tools/ci/superseded.sh against a stand-in gh that reports the pull
# request's current head, or fails.
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
cat >"$tmp/bin/gh" <<'GH'
#!/bin/sh
echo called >>"$STATE/calls"
[ "$1 $2" = "api repos/o/r/pulls/7" ] || { echo "unexpected gh $*" >&2; exit 2; }
[ -n "$NOW" ] || exit 1
echo "$NOW"
GH
chmod +x "$tmp/bin/gh"
failed=0
# check <description> <event> <run head> <current head, empty for a failed lookup> <want exit> <want gh calls>
check() {
	: >"$tmp/calls"
	PATH="$tmp/bin:$PATH" STATE=$tmp EVENT=$2 PR=7 RUN_HEAD=$3 NOW=$4 REPO=o/r sh "$here/superseded.sh" >/dev/null 2>&1
	code=$?
	calls=$(wc -l <"$tmp/calls" | tr -d ' ')
	if [ "$code" != "$5" ] || [ "$calls" != "$6" ]; then
		echo "FAIL: $1: exit $code with $calls gh calls, want exit $5 with $6"
		failed=1
	fi
}
check "same head" pull_request aaa aaa 1 1
check "newer head" pull_request aaa bbb 0 1
check "failed lookup" pull_request aaa "" 1 1
check "push to main" push aaa bbb 1 0
check "dispatch" workflow_dispatch aaa bbb 1 0
check "no run head" pull_request "" bbb 1 0
[ $failed = 0 ] && echo "superseded.sh: all cases pass"
exit $failed
