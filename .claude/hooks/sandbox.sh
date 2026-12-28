#!/usr/bin/env bash
# Claude Code runs this before each shell command of a session and of its
# subagents (.claude/settings.json). Status 2 refuses the command; any other
# failure would let it through, so a hook that cannot run refuses too.
# What it refuses: scripts/tool/sandboxhook.go. The settings start the main
# checkout's hook also in a worktree, whose own is code that is not merged.
tool=$("$(dirname "$0")/../../scripts/build-tool.sh") && [ -n "$tool" ] || {
  echo "The sandbox hook cannot run, so no shell command can. Tell the maintainer." >&2
  exit 2
}
"$tool" sandbox-hook || exit 2
