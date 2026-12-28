#!/usr/bin/env bash
# Claude Code runs this before each shell command of a session and of its
# subagents (.claude/settings.json). Status 2 refuses the command; any other
# failure would let it through, so a hook that cannot run refuses too.
# What it refuses: scripts/tool/sandboxhook.go, always the main checkout's: that
# of a branch is itself code that is not merged.
common=$(git -C "$(dirname "$0")" rev-parse --path-format=absolute --git-common-dir) &&
  tool=$("$common/../scripts/build-tool.sh") && [ -n "$tool" ] || {
  echo "The sandbox hook cannot run, so no shell command can. Tell the maintainer." >&2
  exit 2
}
"$tool" sandbox-hook || exit 2
