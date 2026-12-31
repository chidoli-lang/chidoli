#!/usr/bin/env bash
# Prints the figures by which the nightly's queue is judged (#1328), as
# Markdown: how long CI takes, how long the checks after a merge take, how many
# runs wait and how long, and whether every merge has a complete run of its own.
# Usage: scripts/ci-figures.sh <from> <to>     both like 2026-12-31T05:00:00Z
#
# The rules, fixed before the first figure after the change was known:
# - The baseline is from the merge of #1296 (2026-12-30T14:57:00Z) to the
#   merge of the queue, and is printed again then; the trial starts there.
# - The trial is judged, on #1328, by the first workflow review after it has at
#   least 30 runs of pull requests that ran the tests, 20 merges and 3 days.
#   After 14 days the next session judges it, also if no review is due. With
#   fewer runs or merges it says so and draws no conclusion.
# - The trial ends if the share of pull-request runs over 300 s does not fall
#   below 4 of 30, if a fault on main was found late because of it, or if more
#   than a third of the merges lost their run at first, also if it was started
#   again later.
# - Every merge needs a complete run of its own. One without is started again
#   at once, and the queue is judged anew. scripts/failed-runs.sh, with which
#   every session begins, names a run that was cancelled and a merge that never
#   got one, and says how each is tested after all.
#
# A CI run counts when it ended as success, failure or timed out, at the first
# attempt, and ran the tests; a run that a newer push replaced does not.
# "Required" means the checks "paths" and "go" of CI; "human-gate" waits for
# people and is left out. A nightly run counts for the merge of its commit,
# with the jobs of all its attempts, but the time of its "checks" jobs only at
# the first attempt; it is looked for until a day after <to>. If the run after
# the push is missing or was lost, one started by hand on the same commit, at any
# time since, counts in its place once it passed, but the merge stays among those
# that lost their run at first.
# A run waits from its creation until GitHub makes its jobs. Of the runs that
# wait or go on, only those that wait now are in the figures on waiting. One that
# was started again waits since then; once it has ended, its wait is not counted.
# Times are in seconds. Random programs are those that passed, by the logs,
# which GitHub keeps for 90 days; a job whose log does not say is counted.
# Exits with 1, and may have printed a part, if GitHub cannot be read.
# scripts/test-ci-figures.sh tests this script.
set -euo pipefail

form='^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$'
[[ "${1:-}" =~ $form && "${2:-}" =~ $form && "$1" < "$2" ]] || { sed -n '5p' "$0" >&2; exit 2; }
from="$1" to="$2"
now="${CHIDOLI_NOW:-$(date +%s)}"   # set only by tests
export REPO="${CHIDOLI_REPO:-chidoli-lang/chidoli}"
OUT=$(mktemp -d)
export OUT
trap 'rm -rf "$OUT"' EXIT

FIELDS='{id, event, status, conclusion, head_sha, run_attempt, created_at, run_started_at, updated_at}'

# fetch <workflow> <end> <filter of the jobs>: its runs from <from> to <end>,
# one JSON object for each line, and the jobs of each finished one in
# jobs-<id>. GitHub gives at most 1,000 runs for one question, so each day is
# asked for alone; a run on the border of two days comes twice.
fetch() {
  local a b all
  jq -nr --arg from "$from" --arg to "$2" \
    '($to | fromdateiso8601) as $e | range($from | fromdateiso8601; $e; 86400) | "\(todate) \([. + 86400, $e] | min | todate)"' |
    while read -r a b; do
      gh api --paginate "repos/$REPO/actions/workflows/$1/runs?created=$a..$b&per_page=100" \
        --jq '{total: .total_count, runs: [.workflow_runs[] | '"$FIELDS"']}' > "$OUT/day"
      all=$(jq -s 'map(.total) | max // 0' "$OUT/day")
      [ "$all" -le 1000 ] || { echo "More than 1,000 runs of $1 from $a to $b: GitHub leaves some out." >&2; exit 1; }
      jq -c '.runs[]' "$OUT/day"
    done > "$OUT/twice"
  jq -sc 'unique_by(.id)[]' "$OUT/twice" > "$OUT/$1"
  jobs_of "$OUT/$1" "$3"
}
# jobs_of <file with runs> <filter of the jobs>
jobs_of() {
  # shellcheck disable=SC2016 # the inner shell expands these
  jq -r 'select(.status == "completed") | .id' "$1" | FILTER="$2" xargs -P 8 -I '{}' bash -c \
    'gh api --paginate "repos/$REPO/actions/runs/{}/jobs?filter=$FILTER&per_page=100" --jq "{run: {}, job: .jobs[]}" > "$OUT/jobs-{}"' || exit 1
}
gh api --paginate "repos/$REPO/commits?sha=main&since=$from&until=$to&per_page=100" \
  --jq '.[] | {sha, date: .commit.committer.date}' > "$OUT/merges"
fetch ci.yml "$to" latest
fetch nightly.yml "$(jq -nr --arg to "$to" '$to | fromdateiso8601 + 86400 | todate')" all
jq -c --slurpfile m "$OUT/merges" 'select(.event == "push" and (.head_sha | IN($m[].sha)))' "$OUT/nightly.yml" > "$OUT/after"

# A merge whose run is missing or was lost may have one started by hand, also
# later than the runs above and while the lost one runs again. The first that
# passed stands for it, else one that waits or goes on; one that ended otherwise
# is only counted and named.
jq -r --slurpfile after "$OUT/after" '.sha | select(IN($after[]
  | select(.run_attempt == 1 and (.status != "completed" or (.conclusion | IN("success", "failure", "timed_out")))) | .head_sha) | not)' "$OUT/merges" |
  while read -r commit; do
    gh api --paginate "repos/$REPO/actions/workflows/nightly.yml/runs?head_sha=$commit&per_page=100" \
      --jq ".workflow_runs[] | select(.event == \"workflow_dispatch\") | $FIELDS" || exit 1
  done > "$OUT/by-hand"
# A run after the push that ended whole at a later attempt needs none instead.
jq -sc --slurpfile after "$OUT/after" 'group_by(.head_sha)[]
  | select(.[0].head_sha | IN($after[] | select(.status == "completed" and (.conclusion | IN("success", "failure", "timed_out"))) | .head_sha) | not)
  | (map(select(.conclusion == "success")) | min_by([.updated_at, .id])) // (map(select(.status != "completed")) | min_by(.id)) // empty' \
  "$OUT/by-hand" > "$OUT/instead"
jobs_of "$OUT/instead" all
cat "$OUT/instead" >> "$OUT/after"

# How the first attempt ended of each run that was started again.
jq -r 'select(.run_attempt > 1 and .event == "push") | .id' "$OUT/after" | while read -r id; do
  gh api "repos/$REPO/actions/runs/$id/attempts/1" --jq '{sha: .head_sha, conclusion}'
done > "$OUT/first"

# The programs that passed, from the logs of the jobs with random programs.
jq -r 'select(.status == "completed") | .id' "$OUT/after" | while read -r id; do
  jq -r 'select(.job.name | test("random programs\\)$")) | select(.job.conclusion != "skipped") | "\(.job.id) \(.job.conclusion)"' "$OUT/jobs-$id"
done | sort -u > "$OUT/random"
# A job that was cancelled may have no log; for any other that is an error.
# shellcheck disable=SC2016 # the inner shell expands these
xargs -P 8 -I '{}' bash -c \
  'read -r job end <<< "{}"
   gh api --allow-escape-sequences "repos/$REPO/actions/jobs/$job/logs" > "$OUT/log-$job" || [ "$end" = cancelled ]' < "$OUT/random" || exit 1
while read -r job _; do
  n=$(sed -nE 's/^.* ([0-9]+) of [0-9]+ programs passed .*$/\1/p' "$OUT/log-$job")
  # A job that stopped before its last line passed an unknown number.
  echo "${n:-null}"
done < "$OUT/random" > "$OUT/programs"

cat "$OUT"/jobs-* > "$OUT/jobs" 2>/dev/null || : > "$OUT/jobs"
jq -nr --arg from "$from" --arg to "$to" --argjson now "$now" \
  --slurpfile ci "$OUT/ci.yml" --slurpfile after "$OUT/after" --slurpfile jobs "$OUT/jobs" \
  --slurpfile merges "$OUT/merges" --slurpfile programs "$OUT/programs" --slurpfile first "$OUT/first" --slurpfile hand "$OUT/by-hand" '
  def secs: fromdateiso8601;
  def median: sort | if length == 0 then "-" elif length % 2 == 1 then .[(length - 1) / 2]
    else ((.[length / 2 - 1] + .[length / 2]) / 2 | floor) end;
  def longest: max // "-";
  def span: (map(.completed_at | secs) | max) - (map(.started_at | secs) | min);
  def busy: map((.completed_at | secs) - (.started_at | secs)) | add // 0;
  def whole: IN("success", "failure", "timed_out");
  def ended: .status == "completed" and (.conclusion | whole);
  def waits: .status != "completed" and .status != "in_progress";
  ($jobs | unique_by([.run, .job.id]) | group_by(.run) | map({key: (.[0].run | tostring), value: map(.job | select(.conclusion != "skipped"))}) | from_entries) as $of
  | def jobs: $of[.id | tostring] // [];
    def tests: jobs | map(select(.name | startswith("test (")));
    def ran: tests | any(.[].steps[]?; .name == "Vet and test" and .conclusion != "skipped");
    def row($name): map(tests | span) as $t
      | map((.run_started_at | secs) as $s
          | (jobs | map(select(.name == "paths" or .name == "go") | .completed_at | secs) | max) - $s) as $r
      | "| \($name) | \(length) | \($t | median) | \($t | longest) | \($t | map(select(. > 300)) | length) | \($r | median) | \($r | longest) | \(map(jobs | length) | median) | \(map(jobs | busy) | median) |";
    ($ci | map(select(ended and .run_attempt == 1 and ran))) as $runs
  | ($after | map(select(ended))) as $done
  | ($done | map(.head_sha as $c | ($merges[] | select(.sha == $c) | .date | secs) as $s | (jobs | map(.completed_at | secs) | max) - $s)) as $wait
  | ($done | map(select(.run_attempt == 1 and .event == "push") | jobs | map(select(.name | startswith("checks ("))) | select(length > 0) | span)) as $checks
  | ($after | map(select(.event == "push") | (.run_started_at | secs) as $s
      | if waits then {s: $s, e: $now, open: true}
        elif ended and .run_attempt == 1 then {s: $s, e: (jobs | map(.created_at | secs) | min)} else empty end)) as $queue
  | ($queue | map(select(.open | not) | .e - .s)) as $waited
  | ($merges | map(.sha as $c | . + {own: ($done | any(.head_sha == $c)),
      lost: ($after | map(select(.event == "push" and .head_sha == $c)) | .[0]
        | if . == null then true
          elif .run_attempt > 1 then $first | map(select(.sha == $c)) | .[0].conclusion | whole | not
          else .status == "completed" and (.conclusion | whole | not) end),
      open: ($after | any(.head_sha == $c and .status != "completed"))})) as $m
  | (($to | secs) - ($from | secs)) as $length
  | "Period: \($from) to \($to), \($length / 360 | round / 10) hours.",
    "",
    "| CI | Runs | Tests, median | Longest | Over 300 s | Start to required checks, median | Longest | Jobs, median | Machine time, median |",
    "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
    ($runs | map(select(.event == "pull_request")) | row("Pull requests")),
    ($runs | map(select(.event == "push")) | row("Pushes")),
    "",
    "Runs at a second or later attempt, left out: \($ci | map(select(.run_attempt > 1)) | length).",
    "",
    "| After a merge | |",
    "| --- | ---: |",
    "| Merges | \($m | length) |",
    "| Merges for each day | \(($m | length) * 864000 / $length | round / 10) |",
    "| Most merges within one hour | \([$m[].date | secs] as $d | [$d[] as $x | $d | map(select(. >= $x and . < $x + 3600)) | length] | max // 0) |",
    "| Complete nightly runs | \($done | length) |",
    "| Of these failed | \($done | map(select(.conclusion != "success")) | length) |",
    "| Jobs of a run, median | \($done | map(jobs | length) | median) |",
    "| First to last of the `checks` jobs at the first attempt, median | \($checks | median) |",
    "| The same, longest | \($checks | longest) |",
    "| Merge to the end of its run, median | \($wait | median) |",
    "| The same, longest | \($wait | longest) |",
    "| Creation of a run to its start, median | \($waited | median) |",
    "| The same, longest | \($waited | longest) |",
    "| Most runs that waited 10 s or longer at one time | \([$queue[] | select(.e - .s >= 10)] as $q | [$q[].s as $x | $q | map(select(.s <= $x and $x < .e)) | length] | max // 0) |",
    "| Runs that wait now | \($queue | map(select(.open)) | length) |",
    "| Of these the oldest waits for | \($queue | map(select(.open) | .e - .s) | longest) |",
    "| Random programs that passed | \($programs | map(numbers) | add // 0) |",
    "| Jobs with random programs without a count | \($programs | map(select(. == null)) | length) |",
    "| Merges whose run waits or goes on | \($m | map(select(.own | not) | select(.open)) | length) |",
    "| Merges that lost their run at first (more than a third ends the trial) | \($m | map(select(.lost)) | length) |",
    "| Runs started by hand in place of a lost one | \($after | map(select(.event == "workflow_dispatch")) | length) |",
    "| Runs started by hand that did not pass | \($hand | map(select(.status == "completed" and .conclusion != "success")) | length) |",
    "| Merges without a run of their own | \($m | map(select((.own or .open) | not)) | length) |",
    "",
    ($m[] | select((.own or .open) | not) | "No complete run: \(.sha)"),
    ($hand[] | select(.status == "completed" and .conclusion != "success") | "Did not pass, started by hand: run \(.id), \(.head_sha)"),
    ($done[] | select(.conclusion != "success") | "Failed after a merge: run \(.id), \(.head_sha)")
  '
