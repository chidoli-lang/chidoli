# What reviews and trials of faults cost

Asked by the maintainer in #1388: what a check costs is recorded where its
result is, so that it can be judged whether it is worth it. This changes
records only. No check is left out because its cost is missing or high; that
needs a decision of the maintainer on a [workflow
review](review-tiers.md#reviewing-the-workflow).

## In the answer to a review

Every `Tally:` line but Copilot's ends with `; cost <n> s, <n> tokens`, and
every series of trials has the line

```text
Faults: 12 tried, 11 noticed, 1 not (finding 2); cost 95 s, 410 s of computing; later: 8.7
```

`later` is left out if there is nothing. `scripts/as-app.sh` refuses such a
line without its cost; that a line is missing altogether it cannot tell. A part that was not measured is `missing`, never estimated.

| Reviewer | Where the cost comes from |
| --- | --- |
| Codex, Antigravity | `scripts/costs.sh runs "<number> round 1" "<agent> <model>"`, as in `runs.tsv`: the runs of `run-agent.sh` with that model and `CHIDOLI_RUN_FOR` set to that text, also failed ones |
| Subagent | `scripts/costs.sh transcript <file>`, its transcript below `~/.claude/projects/` |
| Session | the same with its own transcript and `<from> <to>`, the times (`date -u +%Y-%m-%dT%H:%M:%SZ`) at which its reading began and ended |
| Trials with `scripts/tool faults` | the last line that it prints, also when it was stopped |
| Trials by hand | `time` before the command that runs them all: `total` is the time, `user` and `system` together the computing |

For a decision review the text is `"<number> decision review, round 1"`, for an
extra review `"<number> extra review 1"`, each with a number of its own, for a
run that writes `"<number> write"`. A run without `CHIDOLI_RUN_FOR` is recorded
with `missing`, and `run-agent.sh` warns.

**Seconds** are elapsed time; that of a session has its waiting in it, so it
does nothing else between the two times. **Tokens** are as Codex and
Antigravity report them. For Claude Code they are the input, what was written
to the cache and the output, but not what was read from the cache. So tokens
compare the reviews of one reviewer with each other, not one reviewer with
another.

## In the workflow review

`scripts/costs.sh report <from> <to>` reads these lines in the App's comments
and prints the findings, the cost, and the cost for each blocking and for each
finding, by kind of review and reviewer, and the same for the trials of faults
(for each fault not noticed, since those are the gaps they find). Where some
costs are missing, it says how many reviews the sum is from, and divides only
by the findings of these. Lines from before #1388 have no cost.

Its last table has all runs of `run-agent.sh` in that time by agent, model and
mode: how many, how many failed or name nothing they were for, seconds and
tokens. So a run that led to no line is seen too.
