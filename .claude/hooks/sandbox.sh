#!/usr/bin/env bash
# Claude Code runs this before each shell command of a session and of its
# subagents (.claude/settings.json). Status 2 refuses the command; the settings
# turn every other failure into it, so a hook that cannot run refuses too
# (scripts/test-sandbox-hook.sh tests that).
# What it refuses: scripts/tool/sandboxhook.go. The settings start the main
# checkout's hook also in a worktree, whose own is code that is not merged.
root=$(cd "$(dirname "$0")/../.." && pwd -P) && tool=$("$root/scripts/build-tool.sh") && [ -n "$tool" ] || {
  echo "The sandbox hook cannot run, so no shell command can. Tell the maintainer." >&2
  exit 2
}
exec "$tool" sandbox-hook "$root"
