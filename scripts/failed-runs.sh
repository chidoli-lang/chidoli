#!/usr/bin/env bash
# Prints the id of each failed run among the 1,000 newest on main and among the
# nightly runs after the merges of the last 14 days, and the commit of each of these merges for which GitHub made no nightly run
# at all, one for each line ("One pass" in docs/workflow.md, step 1: a commit
# is dealt with like the id of a failed run). On standard error it says how
# many nightly runs wait after a merge, and since when the oldest does.
# Usage: scripts/failed-runs.sh
# A finished run failed unless it ended as success, skipped, neutral or
# cancelled. GitHub also calls a run cancelled when a job went over its time
# limit: that one failed too, which only the note on the job tells (#1080).
# A cancelled nightly run after a push counts too: every merge needs a complete
# run of its own (#1328), so its run has to be started again
# (gh run rerun <id>), which tests the same commit under the same id. So its
# issue stays open until that run has finished and what it found is settled.
# After 30 days GitHub refuses that; then the way below serves.
# A merge without any run has no id to start again. The same commit is tested by
# a run started by hand on a tag of its own, deleted once the run has ended:
#   gh api repos/chidoli-lang/chidoli/git/refs -f ref=refs/tags/nightly-<commit> -f sha=<commit>
#   gh workflow run nightly.yml --ref nightly-<commit> -f compare=false
#   gh api -X DELETE repos/chidoli-lang/chidoli/git/refs/tags/nightly-<commit>
# The App may start no run, so the issue asks the maintainer for it. The commit
# is printed until such a run has passed; its issue stays open as above. One that
# failed is printed too, by its id.
# A merge of the last 15 minutes is left for the next time.
# A run that was started again waits since then, not since it was first made.
# Any other cancelled run does not count.
# Exits with 1, and may have printed only a part, if GitHub cannot be read.
# scripts/test-failed-runs.sh tests this script.
set -euo pipefail

repo="${CHIDOLI_REPO:-chidoli-lang/chidoli}"
now="${CHIDOLI_NOW:-$(date +%s)}"   # set only by tests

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

# The lists, read at the same time.
since=$(jq -nr --argjson now "$now" '$now - 14 * 86400 | todate')
until=$(jq -nr --argjson now "$now" '$now - 900 | todate')
row='.workflow_runs[] | "\(.head_sha) \(.event) \(.status) \(.run_started_at | fromdateiso8601) \(.id) \(.conclusion)"'
passed=' workflow_dispatch completed .* success$'
lists=$(mktemp -d)
trap 'rm -rf "$lists"' EXIT
gh run list --repo "$repo" --branch main --limit 1000 --json databaseId,status,conclusion,workflowName,event,headSha \
  --jq '.[] | select(.status == "completed") | "\(.databaseId) \(if .conclusion == "cancelled" and .workflowName == "nightly" and .event == "push" then "lost \(.headSha)" else .conclusion end)"' > "$lists/runs" &
pids=($!)
gh api --paginate "repos/$repo/commits?sha=main&since=$since&until=$until&per_page=100" --jq '.[].sha' > "$lists/merges" &
pids+=($!)
gh api --paginate "repos/$repo/actions/workflows/nightly.yml/runs?event=push&branch=main&created=>=$since&per_page=100" \
  --jq "$row" > "$lists/nightly" &
pids+=($!)
gh api --paginate "repos/$repo/actions/workflows/nightly.yml/runs?event=workflow_dispatch&created=>=$since&per_page=100" \
  --jq '.workflow_runs[] | select(.head_branch | startswith("nightly-")) | select(.status == "completed" and .conclusion != "success") | "\(.id) \(.conclusion)"' > "$lists/by-hand" &
pids+=($!)
for pid in "${pids[@]}"; do wait "$pid" || exit 1; done

# name <id or commit>: prints it, unless it was printed before.
named=" "
name() {
  case "$named" in *" $1 "*) return 0 ;; esac
  named+="$1 "
  echo "$1"
}

# of <commit>: its nightly runs, those by hand too.
of() { gh api --paginate "repos/$repo/actions/workflows/nightly.yml/runs?head_sha=$1&per_page=100" --jq "$row"; }
# lost <id> <commit>: names a cancelled run, unless one by hand passed and no
# job of it went over its time limit.
lost() {
  of "$2" > "$lists/again" || exit 1
  if ! grep -q "$passed" "$lists/again" || over_time "$1"; then name "$1"; fi
}

while read -r id conclusion commit; do
  [ -n "$id" ] || continue   # no run at all
  case "$conclusion" in
    success | skipped | neutral) ;;
    cancelled) if over_time "$id"; then name "$id"; fi ;;
    lost) lost "$id" "$commit" ;;
    *) name "$id" ;;
  esac
done < "$lists/runs"

# Each merge by its commit: its nightly run may be too old for the list above.
# A list of runs has at most 1,000, so GitHub is asked again for each commit
# that the list of nightly runs leaves out.
while read -r commit; do
  grep "^$commit push " "$lists/nightly" > "$lists/of" || {
    of "$commit" > "$lists/of" || exit 1
    grep " push " "$lists/of" >> "$lists/nightly" || :
  }
  if grep -q " push " "$lists/of"; then
    while read -r _ event status _ id conclusion; do
      [ "$event $status" = "push completed" ] || continue
      case "$conclusion" in
        success) ;;
        cancelled) lost "$id" "$commit" ;;
        *) name "$id" ;;
      esac
    done < "$lists/of"
  elif ! grep -q "$passed" "$lists/of"; then
    name "$commit"
  fi
done < "$lists/merges"

# A run by hand on such a tag that failed counts, also if a later one passed:
# it may have found what the other did not.
while read -r id conclusion; do
  if [ "$conclusion" != cancelled ] || over_time "$id"; then name "$id"; fi
done < "$lists/by-hand"

awk -v now="$now" '
  $3 != "completed" && $3 != "in_progress" { n++; if (oldest == "" || $4 < oldest) oldest = $4 }
  END { if (n) printf "Nightly runs that wait after a merge: %d, the oldest for %d minutes.\n", n, (now - oldest) / 60 }
' "$lists/nightly" >&2
