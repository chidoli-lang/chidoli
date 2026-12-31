#!/usr/bin/env bash
# Tests scripts/failed-runs.sh with a stub gh. Run by
# scripts/test-scripts.sh.
# Usage: scripts/test-failed-runs.sh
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
file=""
case "$1 $2" in
  "run list")
    [ $# -eq 12 ] && [ "${*:3:9}" = "--repo o/r --branch main --limit 1000 --json databaseId,status,conclusion,workflowName,event,headSha --jq" ] && file=runs ;;
  "api --paginate")
    case "$3" in
      "repos/o/r/commits?sha=main&since=2026-01-01T00:00:00Z&until=2026-01-14T23:45:00Z&per_page=100") file=merges ;;
      "repos/o/r/actions/workflows/nightly.yml/runs?event=push&branch=main&created=>=2026-01-01T00:00:00Z&per_page=100") file=nightly ;;
      "repos/o/r/actions/workflows/nightly.yml/runs?event=workflow_dispatch&created=>=2026-01-01T00:00:00Z&per_page=100") file=by-hand ;;
      repos/o/r/actions/workflows/nightly.yml/runs\?head_sha=*) file=${3#*head_sha=}; file=of-${file%%&*} ;;
      repos/o/r/actions/runs/*/jobs\?filter=all\&*) file=${3#repos/o/r/actions/runs/}; file=jobs-${file%%/*} ;;
      repos/o/r/check-runs/*/annotations\?*) file=${3#repos/o/r/check-runs/}; file=notes-${file%%/*} ;;
    esac ;;
esac
[ -n "$file" ] && [ -f "$STUB_DIR/$file" ] || { echo "HTTP 500: $*" >&2; exit 1; }
while [ "$1" != --jq ]; do shift; done
jq -r "$2" < "$STUB_DIR/$file"
[ ! -f "$STUB_DIR/$file.fails" ] || exit 4
STUB
chmod +x "$tmp/bin/gh"
export PATH="$tmp/bin:$PATH" STUB_DIR="$tmp" CHIDOLI_REPO=o/r CHIDOLI_NOW=1768435200   # 2026-01-15
echo '[]' > "$tmp/merges"
echo '{"workflow_runs":[]}' | tee "$tmp/nightly" > "$tmp/by-hand"

failed=0
# expect <name> <status> <wanted ids, each with a ; after it>
expect() {
  local st=0 got
  got=$("$src/failed-runs.sh" 2>/dev/null | tr "\n" ";") || st=$?
  if [ "$st" -eq "$2" ] && { [ "$st" -ne 0 ] || [ "$got" = "$3" ]; }; then echo "ok   failed runs: $1"
  else echo "FAIL failed runs: $1 (exit $st, got \"$got\", want $2 \"$3\")"; failed=1; fi
}
run() { printf '{"databaseId":%s,"status":"%s","conclusion":"%s"}' "$1" "$2" "$3"; }
over='The job has exceeded the maximum execution time of 10m0s'
other='The job running on runner GitHub Actions 7 has exceeded the maximum execution time of 360 minutes.'

expect "runs that cannot be read are an error" 1 ""
echo '[]' > "$tmp/runs"
expect "none" 0 ""
echo "[$(run 9 completed success),$(run 8 completed failure),$(run 7 in_progress ""),$(run 6 completed skipped),$(run 5 completed neutral),$(run 4 completed timed_out),$(run 3 completed startup_failure),$(run 2 completed action_required),$(run 1 completed stale)]" > "$tmp/runs"
expect "by their conclusion" 0 "8;4;3;2;1;"
touch "$tmp/runs.fails"
expect "runs that are read in part are an error" 1 ""
rm "$tmp/runs.fails"
echo "[$(run 2 completed cancelled),$(run 1 completed failure)]" > "$tmp/runs"
expect "jobs that cannot be read are an error" 1 ""
echo '{"jobs":[{"id":20,"conclusion":"success"},{"id":21,"conclusion":"cancelled"},{"id":22,"conclusion":"cancelled"}]}' > "$tmp/jobs-2"
expect "notes that cannot be read are an error" 1 ""
echo '[{"message":"The run was canceled by a user."}]' > "$tmp/notes-21"
echo '[]' > "$tmp/notes-22"
expect "cancelled by hand does not count" 0 "1;"
echo '[{"message":"Testing exceeded the maximum execution time of a parser"}]' > "$tmp/notes-22"
expect "another note with these words does not count" 0 "1;"
echo "[{\"message\":\"Example: $over\"},{\"message\":\"$over, says the test\"},{\"message\":\"Example: $other\"},{\"message\":\"$other Or not.\"}]" > "$tmp/notes-22"
expect "a note that quotes the message does not count" 0 "1;"
echo '[{"message":"The job has exceeded the maximum execution time of a parser"},{"message":"The job running on runner 7 has exceeded the maximum execution time of a parser"}]' > "$tmp/notes-22"
expect "the message without a time does not count" 0 "1;"
echo "[{\"message\":\"Node.js is deprecated\"},{\"message\":\"$over\"}]" > "$tmp/notes-22"
expect "a job over its time limit counts" 0 "2;1;"
echo "[{\"message\":\"$other\"}]" > "$tmp/notes-22"
expect "the other form of the note counts" 0 "2;1;"
echo '[{"message":"The job has exceeded the maximum execution time of 1h0m0s"}]' > "$tmp/notes-22"
expect "a time limit of hours counts" 0 "2;1;"
echo '{"jobs":[{"id":22,"conclusion":"timed_out"}]}' > "$tmp/jobs-2"
expect "a job that GitHub calls timed out counts" 0 "2;1;"
echo '{"jobs":[{"id":20,"conclusion":"success"}]}' > "$tmp/jobs-2"
expect "cancelled before a job began does not count" 0 "1;"

# A nightly run after a push counts when it was cancelled, whatever its jobs say.
of() { printf '{"databaseId":%s,"status":"completed","conclusion":"%s","workflowName":"%s","event":"%s","headSha":"zz"}' "$1" "$2" "$3" "$4"; }
for id in 5 6; do echo '{"jobs":[]}' > "$tmp/jobs-$id"; done
echo "[$(of 7 cancelled nightly push),$(of 6 cancelled nightly schedule),$(of 5 cancelled CI push),$(of 4 success nightly push)]" > "$tmp/runs"
echo '{"workflow_runs":[]}' > "$tmp/of-zz"
expect "a cancelled nightly run after a push counts" 0 "7;"

# Merges without a nightly run. of-<commit> is what GitHub knows of a commit.
# night <commit> <event> <status> <conclusion> [<start of the last attempt>] [<id>]
night() { printf '{"id":%s,"head_sha":"%s","head_branch":"nightly-x","event":"%s","status":"%s","conclusion":"%s","created_at":"2026-01-10T00:00:00Z","run_started_at":"%s"}' "${6:-1}" "$1" "$2" "$3" "$4" "${5:-2026-01-14T00:00:00Z}"; }
known() { local name="$1" IFS=,; shift; echo "{\"workflow_runs\":[$*]}" > "$tmp/$name"; }
echo '[]' > "$tmp/runs"
echo '[{"sha":"aa"},{"sha":"bb"}]' > "$tmp/merges"
known nightly "$(night aa push completed success)"
expect "a commit that cannot be asked for is an error" 1 ""
known of-bb
expect "a merge without any run counts, by its commit" 0 "bb;"
known of-bb "$(night bb push pending "")"
expect "a run that the list left out does not count" 0 ""
known of-bb "$(night bb workflow_dispatch in_progress "")"
expect "started by hand but not finished, it still counts" 0 "bb;"
known of-bb "$(night bb workflow_dispatch completed failure)"
expect "nor does a failed one end it" 0 "bb;"
known of-bb "$(night bb workflow_dispatch completed success)"
expect "one that passed does" 0 ""
known of-bb "$(night bb schedule completed success)"
expect "the run at night is none of its own" 0 "bb;"
known nightly "$(night aa push pending "")" "$(night bb push completed success)"
expect "a run that waits is one" 0 ""
echo "[$(run 9 completed failure)]" > "$tmp/runs"
known nightly; known of-aa; known of-bb
expect "both kinds together" 0 "9;aa;bb;"
# Runs that are too old for the list of all runs.
echo '[]' > "$tmp/runs"
known nightly "$(night aa push completed cancelled "" 31)" "$(night bb push completed success "" 32)"
known of-aa "$(night aa push completed cancelled "" 31)" "$(night aa workflow_dispatch completed failure "" 35)"
expect "a cancelled nightly run counts, also if only its own list has it" 0 "31;"
known of-aa "$(night aa push completed cancelled "" 31)" "$(night aa workflow_dispatch completed success "" 35)"
echo '{"jobs":[]}' > "$tmp/jobs-31"
expect "not once a run by hand passed" 0 ""
echo '{"jobs":[{"id":310,"conclusion":"cancelled"}]}' > "$tmp/jobs-31"; echo "[{\"message\":\"$over\"}]" > "$tmp/notes-310"
expect "but it does if a job went over its time limit" 0 "31;"
echo '{"jobs":[]}' > "$tmp/jobs-31"
echo '[{"databaseId":31,"status":"completed","conclusion":"cancelled","workflowName":"nightly","event":"push","headSha":"aa"}]' > "$tmp/runs"
expect "neither if the list of all runs has it" 0 ""
rm "$tmp/of-aa"
expect "a cancelled run whose commit cannot be asked for is an error" 1 ""
echo '[]' > "$tmp/runs"
known nightly "$(night aa push completed failure "" 31)" "$(night bb push pending "" "" 32)"
expect "a failed one too" 0 "31;"
echo "[$(run 31 completed failure)]" > "$tmp/runs"
expect "a run in both lists is named once" 0 "31;"
echo '[]' > "$tmp/runs"
known nightly "$(night aa push completed success)"
known of-bb "$(night bb push completed cancelled "" 33)" "$(night bb workflow_dispatch completed success "" 34)"
echo '{"jobs":[]}' > "$tmp/jobs-33"
expect "a cancelled one that only the question for its commit finds, tested by hand" 0 ""
known of-bb "$(night bb push completed cancelled "" 33)"
expect "and not tested by hand" 0 "33;"
known of-bb "$(night bb push completed failure "" 33)" "$(night bb workflow_dispatch completed success "" 34)"
expect "a failed one stays, also if one by hand passed" 0 "33;"
known by-hand "$(night bb workflow_dispatch completed failure "" 36)" "$(night bb workflow_dispatch completed timed_out "" 37)" "$(night bb workflow_dispatch completed cancelled "" 38)" \
  "$(night bb workflow_dispatch completed success "" 39)" "$(night bb workflow_dispatch in_progress "" "" 40)" "$(night bb workflow_dispatch completed failure "" 41 | sed s/nightly-x/main/)"
known of-bb "$(night bb workflow_dispatch completed failure "" 36)" "$(night bb workflow_dispatch completed success "" 39)"
echo '{"jobs":[]}' > "$tmp/jobs-38"
expect "a failed run by hand counts, also if a later one passed" 0 "36;37;"
echo '{"jobs":[{"id":380,"conclusion":"cancelled"}]}' > "$tmp/jobs-38"; echo "[{\"message\":\"$over\"}]" > "$tmp/notes-380"
expect "so does one with a job over its time limit" 0 "36;37;38;"
rm "$tmp/jobs-38"
expect "one whose jobs cannot be read is an error" 1 ""
mv "$tmp/by-hand" "$tmp/away-by-hand"
expect "runs by hand that cannot be read are an error" 1 ""
known by-hand
known of-bb "$(night bb push completed success "" 33)"
expect "one that passed and only that question finds" 0 ""
rm "$tmp/merges"
expect "merges that cannot be read are an error" 1 ""
echo '[]' > "$tmp/merges"; mv "$tmp/nightly" "$tmp/away"
expect "nightly runs that cannot be read are an error" 1 ""

# waiting <name> <wanted line on standard error>
waiting() {
  local got
  got=$("$src/failed-runs.sh" 2>&1 >/dev/null) || got="exit $?"
  if [ "$got" = "$2" ]; then echo "ok   failed runs: $1"; else echo "FAIL failed runs: $1 (got \"$got\")"; failed=1; fi
}
echo '[]' > "$tmp/runs"
known nightly "$(night aa push in_progress "" 2026-01-14T20:00:00Z)" "$(night bb push completed success)"
waiting "nothing waits" ""
known nightly "$(night aa push queued "" 2026-01-14T23:30:00Z)" "$(night bb push pending "" 2026-01-14T22:30:00Z)" "$(night cc push in_progress "" 2026-01-14T20:00:00Z)"
waiting "how many wait, and the oldest" "Nightly runs that wait after a merge: 2, the oldest for 90 minutes."

echo '[{"sha":"dd"}]' > "$tmp/merges"
known of-dd "$(night dd push pending "" 2026-01-14T20:00:00Z)"
waiting "one that only the question for its commit finds" "Nightly runs that wait after a merge: 3, the oldest for 240 minutes."

[ "$failed" -eq 0 ] && echo "All tests of the failed runs pass."
exit $failed
