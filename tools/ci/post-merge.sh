#!/bin/sh
# Starts CI on main when main's head commit has no CI run. A merge made
# with the workflow's token, as auto-merge turned on by the autosubmit
# workflow makes it, starts no workflows at all, so CI's push run, which a
# release needs green, would not follow. Merges close together share the
# one run this starts on the newest head. When only paths that CI skips
# (see changes.sh) changed since the newest main commit with a run, it
# does nothing, as a push of them wouldn't start CI either.
# HEAD_SHA overrides main's head, for tests; DRY prints the dispatch
# instead of making it.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=${REPO:?}
head=${HEAD_SHA:-$(gh api "repos/$repo/commits/main" --jq .sha)}
# Runs of ci.yml for main that a push or a dispatch started, newest first,
# queued and running ones included.
runs='[.workflow_runs[] | select(.head_branch == "main" and (.event == "push" or .event == "workflow_dispatch"))]'
n=$(gh api "repos/$repo/actions/workflows/ci.yml/runs?head_sha=$head&per_page=100" --jq "$runs | length")
if [ "$n" -gt 0 ]; then
	echo "main $head has $n CI run(s); nothing to do"
	exit 0
fi
last=$(gh api "repos/$repo/actions/workflows/ci.yml/runs?branch=main&per_page=100" --jq "$runs | map(.head_sha) | first // \"\"")
if [ -n "$last" ]; then
	# On its own line, so a failed compare (rate limit, server error, a
	# commit gone after a force push) stops the script instead of looking
	# like a change of nothing. An empty list, or the 300 files the compare
	# API stops at, counts as code.
	files=$(gh api "repos/$repo/compare/$last...$head" --jq '.files[].filename')
	count=$(printf '%s' "$files" | grep -c . || true)
	if [ "$count" -gt 0 ] && [ "$count" -lt 300 ]; then
		code=$(printf '%s\n' "$files" | sh "$here/changes.sh")
		if [ "$code" = false ]; then
			echo "main $head has no CI run, but only paths CI skips changed since $last; nothing to do"
			exit 0
		fi
	fi
fi
echo "main $head has no CI run; starting CI on main"
if [ -n "${DRY:-}" ]; then
	echo "would run: gh workflow run ci.yml --repo $repo --ref main"
else
	gh workflow run ci.yml --repo "$repo" --ref main
fi
