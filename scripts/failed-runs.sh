#!/usr/bin/env bash
# Prints the id of each failed run among the 1,000 newest on main, one for
# each line ("One pass" in docs/workflow.md, step 1).
# Usage: scripts/failed-runs.sh
# A finished run failed unless it ended as success, skipped, neutral or
# cancelled. GitHub also calls a run cancelled when a job went over its time
# limit: that one failed too, which only the note on the job tells (#1080).
# A cancelled nightly run after a push counts too: every merge needs a complete
# run of its own (#1328), so its run has to be started again
# (gh run rerun <id>), which tests the same commit under the same id. So its
# issue stays open until that run has finished and what it found is settled.
# Any other cancelled run does not count.
# Exits with 1, and may have printed only a part, if GitHub cannot be read.
# scripts/test-failed-runs.sh tests this script.
set -euo pipefail

repo="${CHIDOLI_REPO:-chidoli-lang/chidoli}"

# over_time <run>: did a job of any attempt go over its time limit?
over_time() {
  local jobs job notes
  jobs=$(gh api --paginate "repos/$repo/actions/runs/$1/jobs?filter=all&per_page=100" \
    --jq '.jobs[] | select(.conclusion == "cancelled" or .conclusion == "timed_out") | .id') || exit 1
  for job in $jobs; do
    notes=$(gh api --paginate "repos/$repo/check-runs/$job/annotations?per_page=100" \
      --jq '.[] | select(.message | test("^The job has exceeded the maximum execution time of ([0-9]+h)?([0-9]+m)?[0-9]+s$|^The job running on runner .* has exceeded the maximum execution time of [0-9]+ minutes?[.]$")) | "over"') || exit 1
    [ -z "$notes" ] || return 0
  done
  return 1
}

runs=$(gh run list --repo "$repo" --branch main --limit 1000 --json databaseId,status,conclusion,workflowName,event \
  --jq '.[] | select(.status == "completed") | "\(.databaseId) \(if .conclusion == "cancelled" and .workflowName == "nightly" and .event == "push" then "lost" else .conclusion end)"') || exit 1
while read -r id conclusion; do
  [ -n "$id" ] || continue   # no run at all
  case "$conclusion" in
    success | skipped | neutral) ;;
    cancelled) if over_time "$id"; then echo "$id"; fi ;;
    *) echo "$id" ;;
  esac
done <<< "$runs"
