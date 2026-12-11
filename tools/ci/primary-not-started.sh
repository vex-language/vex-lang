#!/bin/sh
# Succeeds only when the job named $1 in a run's jobs JSON (read from
# standard input, as the GitHub jobs API returns it) ended cancelled
# without running a single step: a runner was never acquired. A job that
# started and then timed out or was cancelled must not be retried
# elsewhere, since that would hide a hung test.
set -eu
name=$1
jq -e --arg name "$name" '
  [.jobs[] | select(.name == $name)] as $j
  | if ($j | length) == 0 then error("no job named \($name)")
    else ($j | last) as $job
      | if $job.conclusion != "cancelled" then error("\($name) ended \($job.conclusion), not cancelled")
        elif ($job.steps | length) > 0 then error("\($name) ran \($job.steps | length) steps before it ended; not retrying it on another runner")
        else true end
    end' >/dev/null
echo "$name never got a runner; running it on the fallback runner"
