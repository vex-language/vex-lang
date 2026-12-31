#!/bin/sh
# After a pull request's CI run completes (a workflow_run event): if the
# pull request has auto-merge on, waits for GitHub to merge it, which it
# does once ci-gate passes, then runs post-merge.sh, which starts CI on
# main when main's head has no CI run. A merge made with the workflow's
# token starts no workflows, so this is the prompt path; the schedule in
# post-merge-ci.yml is the backstop. Reads only the API: HEAD_SHA is the
# finished run's head commit. TRIES polls (default 12) DELAY seconds apart
# (default 15) bound the wait. POST_MERGE names the script to run after
# the merge, for tests.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
repo=${REPO:?}
sha=${HEAD_SHA:?}
tries=${TRIES:-12}
delay=${DELAY:-15}
post=${POST_MERGE:-$here/post-merge.sh}
case $sha in *[!0-9a-f]* | "") echo "not a commit: $sha" >&2; exit 2 ;; esac
pr=$(gh api "repos/$repo/commits/$sha/pulls" --jq '[.[] | select(.base.ref == "main")] | first | .number // ""')
if [ -z "$pr" ]; then
	echo "$sha belongs to no pull request to main; nothing to do"
	exit 0
fi
i=0
while :; do
	state=$(gh api "repos/$repo/pulls/$pr" --jq '[.merged, .state, (.auto_merge != null)] | map(tostring) | join(" ")')
	case $state in
	"true "*)
		echo "#$pr merged"
		exec sh "$post"
		;;
	"false closed "*)
		echo "#$pr closed without merging; nothing to do"
		exit 0
		;;
	"false open false")
		echo "#$pr has no auto-merge; nothing to do"
		exit 0
		;;
	esac
	i=$((i + 1))
	if [ "$i" -ge "$tries" ]; then
		echo "#$pr hasn't merged after $tries checks; the schedule will look again"
		exit 0
	fi
	sleep "$delay"
done
