#!/usr/bin/env bash
# What reviews and trials of faults cost (docs/costs.md).
# Usage: scripts/costs.sh runs "<number> <what>" "<agent> <model>"
#        scripts/costs.sh transcript <file.jsonl> [<from> <to>]
#        scripts/costs.sh report <from> <to>
# Times are like 2026-12-31T05:00:00Z. runs and transcript print the end of a
# Tally: line, report the tables of a workflow review.
# Exit status 0, or 2 for a usage error, nothing found or a failed read.
set -euo pipefail
tool=$("$(dirname "$0")/build-tool.sh") || exit 2
exec "$tool" costs "$@"
