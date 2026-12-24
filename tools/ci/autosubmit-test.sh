#!/bin/sh
# Checks tools/ci/autosubmit.sh's decisions on made-up events, with DRY so
# no gh command runs.
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
failed=0
# event <action> <auto-merge on: true|false> <label>...
event() {
	action=$1 auto=$2
	shift 2
	labels=$(printf '%s\n' "$@" | jq -R . | jq -s 'map(select(. != "")) | map({name: .})')
	jq -n --arg a "$action" --argjson auto "$auto" --argjson l "$labels" \
		'{action: $a, pull_request: {number: 7, labels: $l, auto_merge: (if $auto then {} else null end)}}' >"$tmp/event.json"
}
# expect <description> <token> <want exit> <pattern that must appear>... ; "!" before a pattern means must not
expect() {
	name=$1 token=$2 want=$3
	shift 3
	out=$(GITHUB_EVENT_PATH=$tmp/event.json REPO=o/r DRY=1 AUTOSUBMIT_TOKEN=$token sh "$here/autosubmit.sh" 2>&1)
	got=$?
	[ "$got" = "$want" ] || { echo "FAIL: $name: exit $got, want $want"; echo "$out"; failed=1; }
	for p in "$@"; do
		case $p in
		!*) if printf '%s' "$out" | grep -qF -- "${p#!}"; then echo "FAIL: $name: has ${p#!}"; failed=1; fi ;;
		*) if ! printf '%s' "$out" | grep -qF -- "$p"; then echo "FAIL: $name: no $p"; echo "$out"; failed=1; fi ;;
		esac
	done
}

event labeled false autosubmit "audit ok"
expect "ready, with the token" tok 0 "--auto --merge"
expect "ready, without the token" "" 1 "needs the AUTOSUBMIT_TOKEN secret" "!--auto --merge"

event labeled false autosubmit "audit ok" "do not merge"
expect "do not merge holds it" tok 0 "nothing to do" "!--auto --merge"

event labeled false autosubmit
expect "no audit yet" tok 0 "nothing to do" "!--auto --merge"

event unlabeled true "audit ok"
expect "autosubmit removed" tok 0 "--disable-auto"

event labeled true autosubmit "audit ok" "do not merge"
expect "do not merge added" tok 0 "--disable-auto"

# The hole this closes: a push after audit ok, with auto-merge on.
event synchronize true autosubmit "audit ok"
expect "new commits after the audit" tok 0 '--remove-label audit ok --add-label needs audit' "--disable-auto" "needs audit again" "!--auto --merge"

event synchronize false autosubmit
expect "new commits before any audit" tok 0 "nothing to do" "!--remove-label" "!--disable-auto"

event reopened false autosubmit "audit ok"
expect "reopened when ready" tok 0 "--auto --merge"

[ "$failed" = 0 ] && echo "autosubmit.sh: all cases pass"
exit "$failed"
