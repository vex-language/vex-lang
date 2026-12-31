#!/bin/sh
# Exits 0 when this run is for a pull request whose head has since moved
# on, so its result no longer matters, and 1 otherwise. A run that isn't
# for a pull request, a missing value or a failed lookup counts as current:
# a check that can't tell never stops a run.
# Environment: EVENT (github.event_name), PR (the pull request's number),
# RUN_HEAD (the head this run is for), REPO (owner/name).
[ "${EVENT:-}" = pull_request ] || exit 1
[ -n "${PR:-}" ] && [ -n "${RUN_HEAD:-}" ] && [ -n "${REPO:-}" ] || exit 1
now=$(gh api "repos/$REPO/pulls/$PR" --jq .head.sha 2>/dev/null) || exit 1
[ -n "$now" ] && [ "$now" != "$RUN_HEAD" ] || exit 1
echo "::notice::pull request #$PR's head is now $now; this run is for $RUN_HEAD, so it's superseded"
exit 0
