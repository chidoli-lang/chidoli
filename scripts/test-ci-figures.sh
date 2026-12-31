#!/usr/bin/env bash
# Tests scripts/ci-figures.sh with a stub gh. Run by scripts/test-scripts.sh.
# Usage: scripts/test-ci-figures.sh
set -euo pipefail

src="$(cd "$(dirname "$0")" && pwd)"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/bin"
# The stub answers from files with the JSON of GitHub, through the real
# filter; a missing file is an error of GitHub.
cat > "$tmp/bin/gh" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
[ "$1" = api ] || exit 1
path="" file="" filter=""
for arg; do
  [ "$filter" != next ] || { filter="$arg"; continue; }
  case "$arg" in repos/*) path="$arg" ;; --jq) filter=next ;; esac
done
[ "$2" != --allow-escape-sequences ] || [[ "$path" == */logs ]] || exit 1
case "$path" in
  "repos/o/r/actions/workflows/ci.yml/runs?created=$WANT&per_page=100") file=ci ;;
  "repos/o/r/actions/workflows/nightly.yml/runs?created=$WANT&per_page=100") file=nightly ;;
  "repos/o/r/actions/workflows/nightly.yml/runs?created=${WANT#*..}..2026-01-03T00:00:00Z&per_page=100") file=nightly-later ;;
  repos/o/r/actions/workflows/nightly.yml/runs\?head_sha=*\&per_page=100) file=${path#*head_sha=}; file=of-${file%%&*} ;;
  repos/o/r/actions/runs/1*/jobs\?filter=latest\&per_page=100 | repos/o/r/actions/runs/[234]*/jobs\?filter=all\&per_page=100) file=${path#repos/o/r/actions/runs/}; file=jobs-${file%%/*} ;;
  repos/o/r/actions/runs/*/attempts/1) file=${path#repos/o/r/actions/runs/}; file=first-${file%%/*} ;;
  repos/o/r/actions/jobs/*/logs) file=${path#repos/o/r/actions/jobs/}; file=log-${file%%/*} ;;
  "repos/o/r/commits?sha=main&since=${WANT%..*}&until=${WANT#*..}&per_page=100") file=commits ;;
esac
[ -n "$file" ] && [ -f "$STUB_DIR/$file" ] || { echo "HTTP 500: $*" >&2; exit 1; }
if [ -n "$filter" ]; then jq -c "$filter" < "$STUB_DIR/$file"; else cat "$STUB_DIR/$file"; fi
STUB
chmod +x "$tmp/bin/gh"
from=2026-01-01T00:00:00Z to=2026-01-02T00:00:00Z
export PATH="$tmp/bin:$PATH" STUB_DIR="$tmp" CHIDOLI_REPO=o/r WANT="$from..$to"
export CHIDOLI_NOW=1767312600   # 87000 s after <from>

failed=0
ok() { echo "ok   figures: $1"; }
bad() { echo "FAIL figures: $1"; failed=1; }
# has <name> <line>: the output has exactly this line.
has() { if grep -qxF -- "$2" "$tmp/out"; then ok "$1"; else bad "$1: no line \"$2\""; fi; }
# at <seconds>: that time after 00:00:00.
at() { printf '2026-01-%02dT%02d:%02d:%02dZ' $(($1 / 86400 + 1)) $(($1 / 3600 % 24)) $(($1 / 60 % 60)) $(($1 % 60)); }
# run <id> <event> <status> <conclusion> <commit> <start> [<attempt>]
# It was made when it started, or at $made.
run() {
  printf '{"id":%s,"event":"%s","status":"%s","conclusion":"%s","head_sha":"%s","head_branch":"b","run_attempt":%s,"created_at":"%s","run_started_at":"%s","updated_at":"%s"}' \
    "$1" "$2" "$3" "$4" "$5" "${7:-1}" "$(at "${made:-$6}")" "$(at "$6")" "$(at "${done:-$6}")"
}
# job <id> <name> <conclusion> <start> <end> [<conclusion of its test step>]
# It was made when it started, or at $made.
job() {
  printf '{"id":%s,"name":"%s","conclusion":"%s","created_at":"%s","started_at":"%s","completed_at":"%s","steps":[{"name":"Vet and test","conclusion":"%s"}]}' \
    "$1" "$2" "$3" "$(at "${made:-$4}")" "$(at "$4")" "$(at "$5")" "${6:-success}"
}
# list <key> <file> <object>...
list() { local key="$1" file="$2" IFS=,; shift 2; echo "{\"total_count\":${total:-$#},\"$key\":[$*]}" > "$tmp/$file"; }
# ci <id> <start> <end of the tests> [<conclusion of the test step>]: paths ends
# after 5 s, two test jobs start after 10 s and 20 s, go ends 7 s after them.
ci() {
  list jobs "jobs-$1" "$(job 1 paths success "$2" $(($2 + 5)))" "$(job 2 "test (a)" success $(($2 + 10)) $(($2 + 50)) "${4:-success}")" \
    "$(job 3 "test (b)" success $(($2 + 20)) "$3" "${4:-success}")" "$(job 4 go success "$3" $(($3 + 7)))"
}

# Pull requests: tests of 300 s, 301 s and 100 s. Left out: one that only
# changed documents, one that was replaced, one at its second attempt, one
# that goes on.
list workflow_runs ci "$(run 11 pull_request completed success x 0)" "$(run 12 pull_request completed failure x 1000)" \
  "$(run 13 pull_request completed success x 2000)" "$(run 14 pull_request completed success x 3000)" \
  "$(run 15 pull_request completed cancelled x 4000)" "$(run 16 pull_request completed success x 5000 2)" \
  "$(run 17 pull_request in_progress "" x 6000)" "$(run 18 push completed success a 100)" "$(run 19 push completed success b 200)"
ci 11 0 310; ci 12 1000 1311; ci 13 2000 2110; ci 14 3000 3900 skipped; ci 15 4000 4900; ci 16 5000 5900
ci 18 100 210; ci 19 200 330
# Merges a (passed), b (failed), c (cancelled), d (waits), e (no run at all),
# f (passed; it started after the period). a and b merged 10 s before their
# runs came. Run 22 comes twice, as on the border of two days, and its second
# attempt ran one job again; GitHub lists job 205 for both. Run 26 is of a commit before the period.
echo "[$(for m in a:90 b:190 c:3789 d:3790 e:9000 f:86390 g:19990 h:29990 i:39990 j:50000 k:60000 l:70000 m:86399 n:1000 o:76000; do printf '{"sha":"%s","commit":{"committer":{"date":"%s"}}},' "${m%:*}" "$(at "${m#*:}")"; done | sed 's/,$//')]" > "$tmp/commits"
list workflow_runs nightly "$(run 21 push completed success a 100)" "$(run 22 push completed failure b 200 2)" \
  "$(run 26 push completed success before 5)" "$(run 28 push completed success g 20000 2)" "$(run 29 push completed cancelled h 30000 2)" "$(run 30 push completed cancelled i 40000 2)" \
  "$(run 32 push completed cancelled k 60010)" "$(run 34 workflow_dispatch completed success a 62000)" \
  "$(run 35 push in_progress "" l 70000)" "$(made=1010 run 37 push pending "" n 80000 2)" "$(run 23 push completed cancelled c 3799)" "$(run 24 push pending "" d 3800)" "$(run 25 schedule completed success e 9000)"
list workflow_runs nightly-later "$(run 22 push completed failure b 200 2)" "$(run 27 push completed success f 86410)" "$(run 36 push completed success m 86425)"
list jobs jobs-26 "$(job 260 "checks (x, plain random programs)" success 5 90000)"
# Run 36, of merge m, comes just when run 27 no longer waits.
list jobs jobs-27 "$(made=86425 job 270 "checks (x, other tests)" success 86430 86440)"
list jobs jobs-36 "$(job 360 "checks (x, other tests)" success 86435 86450)"
list jobs jobs-21 "$(job 201 "checks (x, plain random programs)" success 110 200)" "$(job 202 "checks (x, other tests)" success 150 400)" \
  "$(job 203 scripts success 150 500)" "$(job 204 fuzz skipped 100 100)"
list jobs jobs-22 "$(job 205 "checks (x, other random programs)" failure 700 800)" "$(job 206 "checks (y, other random programs)" failure 700 900)" \
  "$(job 209 "checks (y, other random programs)" cancelled 1000 1100)" "$(job 210 fuzz skipped 200 200)" \
  "$(job 205 "checks (x, other random programs)" failure 700 800)"
# Run 22 failed at first; run 28, of merge g, was cancelled and then passed;
# runs 29 and 30, of merges h and i, failed and were then cancelled. Merge j got
# no run after the push and k a cancelled one; both were tested by hand, j at the
# third try and k two days later. The run by hand of merge a, which has its own,
# does not count. Run 37, of merge n, was cancelled and waits again. Merge o got
# no run; one by hand failed and another goes on.
for m in c e h i n; do list workflow_runs "of-$m"; done
list workflow_runs of-e "$(run 25 schedule completed success e 9000)"
list workflow_runs of-c "$(run 23 push completed cancelled c 3799)" "$(run 40 workflow_dispatch completed failure c 5000)"
# Run 28, of merge g, passed at its second attempt; one by hand had failed before,
# and one passed that is not needed.
list workflow_runs of-b; list workflow_runs of-g "$(run 47 workflow_dispatch completed failure g 21000)" "$(run 48 workflow_dispatch completed success g 22000)"
list workflow_runs of-j "$(run 41 workflow_dispatch completed failure j 50500)" "$(run 42 workflow_dispatch completed cancelled j 50700)" \
  "$(done=51100 run 31 workflow_dispatch completed success j 51000)" "$(done=90000 run 3 workflow_dispatch completed success j 50100 2)" "$(run 43 workflow_dispatch completed success j 52000)"
list workflow_runs of-k "$(run 33 workflow_dispatch completed success k 233000)"
list workflow_runs of-o "$(run 44 workflow_dispatch completed failure o 76500)" "$(run 45 workflow_dispatch in_progress "" o 77000)"
echo '{"head_sha":"n","conclusion":"cancelled"}' > "$tmp/first-37"
echo '{"jobs":[]}' > "$tmp/jobs-32"
list jobs jobs-31 "$(job 310 "checks (x, other tests)" success 51000 51100)"
list jobs jobs-33 "$(job 330 "checks (x, plain random programs)" success 233000 233200)"
list jobs jobs-34 "$(job 340 "checks (x, plain random programs)" success 62000 62900)"
echo "2026-01-01T00:01:00Z 50 of 50 programs passed (idx)" > "$tmp/log-330"
echo '{"head_sha":"b","conclusion":"failure"}' > "$tmp/first-22"
echo '{"head_sha":"g","conclusion":"cancelled"}' > "$tmp/first-28"
echo '{"head_sha":"h","conclusion":"failure"}' > "$tmp/first-29"
echo '{"head_sha":"i","conclusion":"failure"}' > "$tmp/first-30"
list jobs jobs-30 "$(job 300 "checks (x, other tests)" cancelled 40000 40400)"
list jobs jobs-29 "$(job 290 "checks (x, other tests)" cancelled 30000 30400)"
list jobs jobs-28 "$(job 280 "checks (x, other tests)" success 20000 20400)"
list jobs jobs-23 "$(job 207 "checks (x, plain random programs)" cancelled 3800 3801)"
list jobs jobs-25 "$(job 208 "checks (x, plain random programs)" success 9000 9100)"
echo "2026-01-01T00:01:00Z 200 of 200 programs passed (idx)" > "$tmp/log-201"
echo "2026-01-01T00:01:00Z 299 of 300 programs passed (checks mod attempt)" > "$tmp/log-205"
echo "2026-01-01T00:01:00Z panic" > "$tmp/log-206"

if "$src/ci-figures.sh" "$from" "$to" > "$tmp/out" 2> "$tmp/err"; then ok "runs"; else bad "runs: $(cat "$tmp/err")"; fi
has "pull requests" "| Pull requests | 3 | 300 | 301 | 1 | 317 | 318 | 4 | 342 |"
has "pushes, a median of two" "| Pushes | 2 | 110 | 120 | 0 | 127 | 137 | 4 | 152 |"
has "a second attempt is counted apart" "Runs at a second or later attempt, left out: 1."
has "merges" "| Merges | 15 |"
has "merges for each day" "| Merges for each day | 15 |"
has "an hour is under 3600 s" "| Most merges within one hour | 3 |"
has "complete runs" "| Complete nightly runs | 7 |"
has "failed runs" "| Of these failed | 1 |"
has "jobs of all attempts, without skipped ones" "| Jobs of a run, median | 1 |"
# shellcheck disable=SC2016 # the backquotes are text
has "checks jobs, median" '| First to last of the `checks` jobs at the first attempt, median | 15 |'
has "from the merge to the end, with the scripts job" "| Merge to the end of its run, median | 410 |"
has "the longest, two days later" "| The same, longest | 173200 |"
has "random programs after a push" "| Random programs that passed | 549 |"
has "jobs without a count, two without a log" "| Jobs with random programs without a count | 3 |"
has "waiting for the start, median" "| Creation of a run to its start, median | 10 |"
has "waiting for the start, longest" "| The same, longest | 15 |"
has "three waited at one time" "| Most runs that waited 10 s or longer at one time | 3 |"
has "runs that wait now, also started again" "| Runs that wait now | 2 |"
has "since when the oldest waits" "| Of these the oldest waits for | 83200 |"
has "runs by hand count only in place of a lost one" "| Runs started by hand in place of a lost one | 3 |"
has "runs by hand that did not pass" "| Runs started by hand that did not pass | 5 |"
has "one before the lost run passed itself" "Did not pass, started by hand: run 47, g"
has "a run that waits" "| Merges whose run waits or goes on | 4 |"
has "cancelled or missing runs" "| Merges without a run of their own | 4 |"
has "a lost run counts, also if it was started again" "| Merges that lost their run at first (more than a third ends the trial) | 7 |"
has "the cancelled one is named" "No complete run: c"
has "a failed run by hand is named, also if a later one passed" "Did not pass, started by hand: run 41, j"
if [ "$(grep -c "Did not pass, started by hand" "$tmp/out")" -eq 5 ]; then ok "no other run by hand is"; else bad "no other run by hand is"; fi
has "the run at night does not count" "No complete run: e"
has "the failed one is named" "Failed after a merge: run 22, b"

# A lost run that waits again, but one by hand passed meanwhile; and a first run
# that waits, for which nobody is asked.
list workflow_runs of-n "$(run 46 workflow_dispatch completed success n 81000)"
list jobs jobs-46 "$(job 460 scripts success 81000 81100)"
"$src/ci-figures.sh" "$from" "$to" > "$tmp/out" 2> "$tmp/err" || bad "tested by hand while it waits again: $(cat "$tmp/err")"
has "tested by hand while it waits again" "| Merges whose run waits or goes on | 3 |"
has "it still lost its run at first" "| Merges that lost their run at first (more than a third ends the trial) | 7 |"

# Nothing at all is no error.
echo '[]' > "$tmp/commits"; list workflow_runs ci; list workflow_runs nightly; list workflow_runs nightly-later
if "$src/ci-figures.sh" "$from" "$to" > "$tmp/out" 2> "$tmp/err"; then ok "an empty period"; else bad "an empty period: $(cat "$tmp/err")"; fi
has "an empty period has no median" "| Pull requests | 0 | - | - | 0 | - | - | - | - |"

# Only a failed run, so that failed and passed ones cannot be mixed up.
echo "[{\"sha\":\"b\",\"commit\":{\"committer\":{\"date\":\"$(at 190)\"}}}]" > "$tmp/commits"
list workflow_runs nightly "$(run 22 push completed failure b 200)"
"$src/ci-figures.sh" "$from" "$to" > "$tmp/out" 2> "$tmp/err" || bad "one failed run: $(cat "$tmp/err")"
has "one failed run" "| Of these failed | 1 |"

# expect <name> <status> <argument>...
expect() {
  local st=0 name="$1" want="$2"
  shift 2
  "$src/ci-figures.sh" "$@" > /dev/null 2>&1 || st=$?
  if [ "$st" -eq "$want" ]; then ok "$name"; else bad "$name (exit $st, want $want)"; fi
}
rm "$tmp/log-205"
expect "a log that cannot be read is an error" 1 "$from" "$to"
echo x > "$tmp/log-205"
expect "without that error it passes" 0 "$from" "$to"
list workflow_runs of-b
total=1000 list workflow_runs nightly
expect "1,000 runs in a day are all given" 0 "$from" "$to"
total=1001 list workflow_runs nightly
expect "with more runs in a day GitHub leaves some out" 1 "$from" "$to"
list workflow_runs nightly
list workflow_runs ci "$(run 19 push completed success a 100)"
rm "$tmp/jobs-19"
expect "jobs that cannot be read are an error" 1 "$from" "$to"
list workflow_runs ci
expect "a merge without a run is no error" 0 "$from" "$to"
rm "$tmp/of-b"
expect "a commit that cannot be asked for is one" 1 "$from" "$to"
list workflow_runs of-b
rm "$tmp/ci"
expect "runs that cannot be read are an error" 1 "$from" "$to"
expect "usage: a time in another form" 2 2026-01-01 "$to"
expect "usage: the end before the start" 2 "$to" "$from"
exit $failed
