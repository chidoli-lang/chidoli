#!/usr/bin/env bash
# Checks the rows under "## Deferred improvements" of an open pull request
# before the maintainer is asked to approve it: each names one issue and one
# version, for an acceptance pull request the next one, as "Records" in
# docs/codebase-review.md says. After the merge they cannot be repaired.
# An issue, or a pull request without that section, passes unless it accepts
# a version. scripts/as-app.sh runs the same check before it offers an item,
# and .github/workflows/human-gate.yml before a merge.
# Usage: scripts/check-deferrals.sh <number>
# With CHIDOLI_KEEP_TOKEN=1 it reads GitHub with GH_TOKEN, not a stored login.
# Exit status 0 means that all is well, 1 a failed check,
# 2 a usage error or a tool that cannot be built.
set -euo pipefail
tool=$("$(dirname "$0")/build-tool.sh") || exit 2
exec "$tool" check-deferrals "$@"
