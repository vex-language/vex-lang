#!/bin/sh
# Succeeds only when the job named $1 never got a runner: in the jobs JSON
# file $2 (as the GitHub jobs API returns it) its last attempt ended
# cancelled without running a single step, and its annotations JSON file
# $3 (the check-run annotations API) says the job was not acquired by a
# runner. A job that started and then timed out or was cancelled must not
# be retried elsewhere, since that would hide a hung test.
set -eu
name=$1
jq -e --arg name "$name" '
  [.jobs[] | select(.name == $name)] as $j
  | if ($j | length) == 0 then error("no job named \($name)")
    else ($j | last) as $job
      | if $job.conclusion != "cancelled" then error("\($name) ended \($job.conclusion), not cancelled")
        elif ($job.steps | length) > 0 then error("\($name) ran \($job.steps | length) steps before it ended; not retrying it on another runner")
        else true end
    end' "$2" >/dev/null
jq -e --arg name "$name" '
  if any(.[]; .message | startswith("The job was not acquired by Runner")) then true
  else error("\($name) has no \"not acquired by Runner\" annotation; not retrying it on another runner") end' "$3" >/dev/null
echo "$name never got a runner; running it on the fallback runner"
