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
    [ $# -eq 12 ] && [ "${*:3:9}" = "--repo o/r --branch main --limit 1000 --json databaseId,status,conclusion,workflowName,event --jq" ] && file=runs ;;
  "api --paginate")
    case "$3" in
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
export PATH="$tmp/bin:$PATH" STUB_DIR="$tmp" CHIDOLI_REPO=o/r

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
of() { printf '{"databaseId":%s,"status":"completed","conclusion":"%s","workflowName":"%s","event":"%s"}' "$1" "$2" "$3" "$4"; }
for id in 5 6; do echo '{"jobs":[]}' > "$tmp/jobs-$id"; done
echo "[$(of 7 cancelled nightly push),$(of 6 cancelled nightly schedule),$(of 5 cancelled CI push),$(of 4 success nightly push)]" > "$tmp/runs"
expect "a cancelled nightly run after a push counts" 0 "7;"

[ "$failed" -eq 0 ] && echo "All tests of the failed runs pass."
exit $failed
