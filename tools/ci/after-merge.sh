#!/bin/sh
# After a pull request's CI run completes (a workflow_run event): when the
# pull request has auto-merge on, waits for GitHub to merge it, which it
# does once ci-gate passes, and reports whether it merged as "merged=true"
# or "merged=false" in $GITHUB_OUTPUT (or on standard output). The
# workflow then runs post-merge.sh in a job of its own. A merge made with
# the workflow's token starts no workflows, so this is the prompt path;
# the schedule in post-merge-ci.yml is the backstop. Reads only the API:
# RUN_SHA is the finished run's head commit. TRIES polls (default 12)
# DELAY seconds apart (default 15) bound the wait.
set -eu
repo=${REPO:?}
sha=${RUN_SHA:?}
tries=${TRIES:-12}
delay=${DELAY:-15}
out=${GITHUB_OUTPUT:-/dev/stdout}
case $sha in *[!0-9a-f]* | "") echo "not a commit: $sha" >&2; exit 2 ;; esac
pr=$(gh api "repos/$repo/commits/$sha/pulls" --jq '[.[] | select(.base.ref == "main")] | first | .number // ""')
if [ -z "$pr" ]; then
	echo "$sha belongs to no pull request to main; nothing to do"
	echo "merged=false" >>"$out"
	exit 0
fi
i=0
while :; do
	state=$(gh api "repos/$repo/pulls/$pr" --jq '[.merged, .state, (.auto_merge != null)] | map(tostring) | join(" ")')
	case $state in
	"true "*)
		echo "#$pr merged"
		echo "merged=true" >>"$out"
		exit 0
		;;
	"false closed "*)
		echo "#$pr closed without merging; nothing to do"
		echo "merged=false" >>"$out"
		exit 0
		;;
	"false open false")
		echo "#$pr has no auto-merge; nothing to do"
		echo "merged=false" >>"$out"
		exit 0
		;;
	esac
	i=$((i + 1))
	if [ "$i" -ge "$tries" ]; then
		echo "#$pr hasn't merged after $tries checks; the schedule will look again"
		echo "merged=false" >>"$out"
		exit 0
	fi
	sleep "$delay"
done
