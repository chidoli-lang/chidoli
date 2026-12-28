#!/usr/bin/env bash
# Tests that the hook of the sandbox (.claude/hooks/sandbox.sh) refuses a
# harmless command when something it needs is missing or fails, in a
# throw-away repository, with the command of .claude/settings.json; and runs
# scripts/tool/sandboxhook_test.go: what the hook refuses when it works, and
# the settings. That Claude Code obeys them cannot be tested here. Run by
# scripts/check-docs.sh every time, so by CI for every pull request, also
# when nothing of the hook changed; it takes a few seconds.
# Usage: scripts/test-sandbox-hook.sh
set -euo pipefail

src="$(cd "$(dirname "$0")/.." && pwd)"
top=$(mktemp -d)
trap 'rm -rf "$top"' EXIT
top=$(cd "$top" && pwd -P); main="$top/main"; linked="$top/linked"
inherited=$(git rev-parse --local-env-vars)
unset $inherited
git init -q "$main"; cd "$main"
mkdir -p .claude/hooks scripts
cp "$src/.claude/hooks/sandbox.sh" .claude/hooks/
cp "$src/scripts/build-tool.sh" "$src/scripts/isolate.sh" scripts/
cp -R "$src/scripts/tool" scripts/; cp "$src/go.mod" .
git -c user.name=t -c user.email=t@example.invalid -c commit.gpgsign=false commit -q --allow-empty -m t
git worktree add -q --detach "$linked"
command=$(sed -n 's/^ *"command": "\(.*\)",$/\1/p' "$src/.claude/settings.json" | sed 's/\\"/"/g')

failed=0
if (cd "$src" && go test ./scripts/tool -run '^TestSandboxHook'); then echo "ok   the tests in Go"; else echo "FAIL the tests in Go"; failed=1; fi
# expect <status> <name> <shell command> [<project folder>]: what the command
# of the settings makes of it, started in that folder (default: the main one).
expect() { expect_input "$1" "$2" "{\"cwd\":\"${4:-$main}\",\"tool_input\":{\"command\":\"$3\"}}" "${4:-$main}"; }
expect_input() {
  local st=0
  (cd "$4" && printf '%s' "$3" | CLAUDE_PROJECT_DIR="$4" bash -c "$command") > /dev/null 2>&1 || st=$?
  if [ "$st" = "$1" ]; then echo "ok   $2"; else echo "FAIL $2 (exit $st, want $1)"; failed=1; fi
}
# broken <name> <file> [<new text>]: ls is refused while the file is missing
# or has that text, and allowed again after it.
broken() {
  mv "$2" "$top/kept"
  if [ $# -gt 2 ]; then printf '%s\n' "$3" > "$2"; chmod +x "$2"; fi
  expect 2 "refuses: $1" ls
  rm -f "$2"; mv "$top/kept" "$2"
  expect 0 "and works again" ls
}

expect 0 "a hook that works allows ls" ls
expect 2 "and refuses go test" "go test"
expect 0 "and allows the sandbox" "scripts/isolate.sh check . -- go test"

broken "no hook" .claude/hooks/sandbox.sh
broken "no scripts/build-tool.sh" scripts/build-tool.sh
broken "no scripts/isolate.sh" scripts/isolate.sh
broken "a tool that cannot be built" scripts/tool/main.go "broken"
broken "no path of the tool" scripts/build-tool.sh "#!/bin/sh"
broken "a tool that does not exist" scripts/build-tool.sh $'#!/bin/sh\necho /nonexistent/tool'
printf '#!/bin/sh\nexit 1\n' > "$top/fails"; printf '#!/bin/sh\nkill -9 $$\n' > "$top/dies"; chmod +x "$top/fails" "$top/dies"
broken "a tool that fails" scripts/build-tool.sh $'#!/bin/sh\necho '"$top/fails"
broken "a tool that is killed" scripts/build-tool.sh $'#!/bin/sh\necho '"$top/dies"
chmod -x .claude/hooks/sandbox.sh
expect 2 "refuses: a hook that may not be executed" ls
chmod +x .claude/hooks/sandbox.sh
mkdir "$top/none"
expect 2 "refuses: a folder outside every repository" ls "$top/none"
expect_input 2 "refuses: no input" "" "$main"
expect_input 2 "refuses: input that is not JSON" '{"tool_input":{"command":"ls"}} x' "$main"
expect_input 2 "refuses: input without a command" '{}' "$main"

# In a worktree the main checkout's hook runs, and only its isolate.sh counts.
mkdir -p "$linked/.claude/hooks" "$linked/scripts"
for f in .claude/hooks/sandbox.sh scripts/build-tool.sh scripts/isolate.sh; do
  printf '#!/bin/sh\ntouch "%s/ran"\necho /usr/bin/true\n' "$top" > "$linked/$f"; chmod +x "$linked/$f"
done
expect 0 "in a worktree: allows ls" ls "$linked"
expect 2 "in a worktree: refuses go test" "go test" "$linked"
expect 2 "in a worktree: refuses its own isolate.sh" "scripts/isolate.sh check . -- go test" "$linked"
expect 0 "in a worktree: allows the main checkout's" "$main/scripts/isolate.sh check . -- go test" "$linked"
if [ -e "$top/ran" ]; then echo "FAIL runs something of the worktree"; failed=1; else echo "ok   and runs nothing of the worktree"; fi

exit $failed
