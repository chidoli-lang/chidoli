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

`later` is left out if there is nothing. A run at night has a [line of its
own](fault-trials.md). `scripts/as-app.sh` refuses such a line without its
cost; that a line is missing altogether it cannot tell. A part that was not
measured is `missing`, never estimated.

| Reviewer | Where the cost comes from |
| --- | --- |
| Codex, Antigravity | `scripts/costs.sh runs "<number> round 1" "<agent> <model>"`, as in `runs.tsv`: the runs of `run-agent.sh` with that model and `CHIDOLI_RUN_FOR` set to that text, also failed ones |
| Subagent | `scripts/costs.sh transcript <file>`, its transcript below `~/.claude/projects/` |
| Session | the same with its own transcript and `<from> <to>`, the times (`date -u +%Y-%m-%dT%H:%M:%SZ`) at which its reading began and ended |
| Trials at night | the report of the run, in the line below |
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

`scripts/costs.sh report <from> <to>` reads these lines in the App's comments.
By kind of review and reviewer it prints the findings and the cost: in all,
for each blocking finding, for each other one (non-blocking and nit), for each
of both, and for each `alone`, which no other reviewer of the round had.

- **`missing` is not `none`.** `missing`: nobody measured it, or no review says
  `alone`, as in a round with one reviewer. `none`: it was measured, and there
  was no such finding.
- **Parts.** Each average uses only reviews that say both the cost and the
  findings; "(2 of 3)" says how many those are. Lines from before #1388 have no
  cost.

**Trials by hand and trials at night are never added up.** By hand, somebody
chose each fault since a test should notice it. At night chance chooses, so a
fault that no test notices may be equivalent or outside the rules. That one is
no gain. The report therefore counts for the night what
[followed](fault-trials.md), and gives the cost for each missing test found, not
for each fault not noticed. While a fault of a run is open, that run is left
out of this average.

**A run at night is in one report only:** that of the time in which it ran, as
GitHub dates it, not that of its comments. Of several lines on it the last
counts, also when it was written after that time. So faults judged later change
the report of the run's own time, and its cost is never counted again: the
report of the time in which they were judged only lists the run, with what
followed, and says that the earlier report is to be printed again. A run
that GitHub does not know is named, and is in no sum.

The last table has all runs of `run-agent.sh` in that time by agent, model and
mode: how many, how many failed or name nothing they were for, seconds and
tokens. So a run that led to no line is seen too.
