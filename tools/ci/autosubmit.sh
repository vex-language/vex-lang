#!/bin/sh
# Decides auto-merge for the pull request of a pull_request_target event
# (GITHUB_EVENT_PATH) and runs the gh commands for it, or prints them when
# DRY is set. It reads only the event, never the pull request's code.
#
# - New commits (synchronize) after `audit ok`: an audit covers one head
#   commit, so the label goes, `needs audit` comes back, auto-merge turns
#   off and a comment says why.
# - Otherwise: `autosubmit` with `audit ok` and without `do not merge`
#   turns auto-merge on, which needs AUTOSUBMIT_TOKEN (a merge with the
#   workflow's token would start no workflows on main); when that stops
#   being true, auto-merge turns off.
set -eu
event=$GITHUB_EVENT_PATH
repo=${REPO:?}
action=$(jq -r '.action' "$event")
pr=$(jq -r '.pull_request.number' "$event")
labels=$(jq -r '.pull_request.labels[].name' "$event")
auto=$(jq -r '.pull_request.auto_merge != null' "$event")
has() { printf '%s\n' "$labels" | grep -qxF "$1"; }
run() {
	if [ -n "${DRY:-}" ]; then
		echo "would run: $*"
	else
		"$@"
	fi
}

if [ "$action" = synchronize ]; then
	if has "audit ok"; then
		echo "#$pr: new commits after audit ok"
		run gh pr edit "$pr" --repo "$repo" --remove-label "audit ok" --add-label "needs audit"
		[ "$auto" = true ] && run gh pr merge "$pr" --repo "$repo" --disable-auto
		run gh pr comment "$pr" --repo "$repo" --body "New commits since the audit; needs audit again."
	else
		echo "#$pr: new commits, not audited yet; nothing to do"
	fi
	exit 0
fi

if has autosubmit && has "audit ok" && ! has "do not merge"; then
	if [ -z "${AUTOSUBMIT_TOKEN:-}" ]; then
		run gh pr comment "$pr" --repo "$repo" --body "autosubmit needs the AUTOSUBMIT_TOKEN secret; merge by hand."
		echo "::error::AUTOSUBMIT_TOKEN isn't set, so auto-merge stays off; merge #$pr by hand"
		exit 1
	fi
	echo "#$pr: autosubmit and audit ok, no do not merge: auto-merge on"
	GH_TOKEN=$AUTOSUBMIT_TOKEN
	export GH_TOKEN
	run gh pr merge "$pr" --repo "$repo" --auto --merge
elif [ "$auto" = true ]; then
	echo "#$pr: no longer ready: auto-merge off"
	run gh pr merge "$pr" --repo "$repo" --disable-auto
else
	echo "#$pr: not ready, and auto-merge is off; nothing to do"
fi
