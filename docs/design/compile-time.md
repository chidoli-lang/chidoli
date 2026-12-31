# Compile time

How the targets of [D26](../decisions.md) are measured. Workloads:

- A fixed generator writes valid programs in canonical layout, functions
  of 20 to 50 lines mixing loops, structs, arrays and integer arithmetic,
  of 1,000, 5,000, 10,000 and about 50,000 lines (the largest within rule
  12.6), plus single functions of 300 and 3,000 lines. Lines are
  non-blank, non-comment lines; bytes and tokens are recorded, and every
  run checks they compile. The late-error workload is the 10,000-line
  program with a type error in its last function.
- A second generator writes Modules 10,000: a program of three modules,
  10,000 lines in all, with what v0.0.6 added: generic types and functions used with
  several types, maps, resources, and C functions given with `--link`. It
  is used for (3) and (4); its build time is recorded with no target.
- A third generator writes Lanes 1,000, with what v0.0.7 added: lanes,
  masks, columns as arguments and `@noalloc`. It is used for (3) and (4);
  its build time is recorded with no target.
- LaneKinds 1,000 is a program of the same kind with lanes of `i32`, `u32` and
  `f64`, which v0.5.0 added. It is used for (3) and (4); its build time is
  recorded with no target.
- AllocFilled 200 is a small program whose functions fill slices with
  `alloc_filled` without a written type, which v0.4.0 added (10.2). It is used
  for (3) and (4); its build time is recorded with no target.
- SliceLoops 125 and 250 each have a worker function with that number of
  loops over a slice, one after the other. They are used for (3), but not
  in the smoke check of pull requests, and for (4), its size and its
  linearity; their build times are recorded with no target ("Very long
  functions").
- The reference machine's CPU, OS, Go and Clang versions are recorded
  with the first baseline and again whenever one changes.

What is measured, from when, and where. Nothing that needs a part of the
compiler that does not exist yet is run; each measurement starts with the
pull request that adds the part it needs.

| Measurement | Starts with | Pull requests that change Go code | Nightly and `bench` |
| --- | --- | --- | --- |
| (1) Front-end throughput: one in-process Go benchmark from source bytes through the last phase that exists, per-phase benchmarks beside it | The lexer | No | The programs of 1,000 to 50,000 lines and the long functions, and linearity |
| (2a) Start-up: `chidoli build` on a file whose first token is a lexical error | The command line | Yes | Yes |
| (2b) Late type error | The type checker | Yes | Yes |
| (3) Full `chidoli build` | C output | 1,000 and 10,000 lines | The samples, the programs of 1,000, 5,000 and 10,000 lines, the long functions, SliceLoops 125 and 250, Modules 10,000, Lanes 1,000, LaneKinds 1,000 and AllocFilled 200 |
| (4) Generated C size: short relative file name, fixed part = the C of `fn main() {}` | C output | Every workload built | Every workload |
| (5) Warm `go build`: build, change one line in a file of the largest compiler package, build again | The first compiler code | Yes | Yes, and a clean build recorded with no target |

Pass rules:

- **Pull requests (smoke check).** One warm-up, then one run of each
  measurement that the table gives for them. The check fails when a measurement cannot run or
  gives a wrong result, and when (4) is above its target. It logs the times
  and never fails on them: it runs beside the other packages' tests, and even
  limits of four times the targets failed under that load without a change
  in the compiler (#814). The nightly run looks for slowdowns after the merge, and the
  label `bench` does before it. The whole check stays within one
  minute of the pull request's run, inside the CI time budget in
  [`docs/workflow.md`](../workflow.md); if it grows past that, workloads move to nightly,
  never the other way.
- **Nightly and `bench` (regressions).** Medians of five runs after a
  warm-up, alternated on one runner with `main` (nightly: the last passing
  nightly). A slowdown counts when the medians differ by more than 5% and
  by more than twice the larger interquartile range; one that counts is
  re-run, and a reproduced 10% fails. Linear: for workloads whose sizes
  differ by a factor r, (1)'s time and allocated bytes and the generated C
  grow at most 1.2 r times. These three are absolute targets (below), not
  regressions: a miss fails a nightly only when missed in three nightly
  runs in a row, and in a `bench` pull request it only shows in the
  summary; the front end's time linearity, missed three times in a row,
  is confirmed on the reference machine instead ("Absolute targets").
- **No earlier result.** The first run of a measurement, or the first after
  its workload or the runner changes, records a baseline and does not
  fail on comparison. The limit of (4) in the smoke check still applies.
- **Absolute targets.** Shared runners are not the reference machine, so
  the checks above catch only large misses and regressions. Each nightly
  run also reports every measurement against its target, scaled by the
  runner's speed on a fixed calibration workload. A target missed on three
  nightly runs in a row opens a `found-in-review` issue for the current
  version, which blocks its acceptance until it is fixed. The front
  end's time linearity is the exception, as the target holds on the
  reference machine and shared runners have missed it where that machine
  did not (#487): missed on three nightly runs in a row, it is reported
  apart (`confirm_on_reference` in the report of `bench/compiletime`)
  without failing the nightly, and the orchestrator measures it on the
  reference machine, at the commit of the last of those runs, with the
  nightly's command and medians of five. A miss confirmed there opens or
  keeps the blocking issue; a pass clears it.
- **Version acceptance.** Before a version is offered to the maintainer
  for acceptance, the orchestrator runs every measurement that has started
  on the reference machine, medians of five, and posts the results with
  each target, the linearity targets included, in the acceptance pull
  request. A missed target blocks the
  acceptance unless the maintainer loosens it (a decision change).
- **Shape of the generated C.** GCC's parser spends time on every forward
  `goto` still open when a block closes. A `match` whose `switch` came
  first left one per arm open across every arm's block: 65,536 arms took
  72 s with GCC 15.2 and a few seconds with Clang. So 14.5 puts the
  `switch` after the arms and has each arm jump backward to a shared
  label: two forward jumps per `match`, 6.5 s for the same program (#350).
- **Very long functions.** Clang's time grows faster than the source when
  one function has very many loops over a slice. SliceLoops, built with
  `--no-cache` on the reference machine (Clang 21, 2026-12-27, processor
  time, the median of three runs):

  | Loops | Source | C, whole file | Build |
  | --- | --- | --- | --- |
  | 125 in one function | 21 kB | 105 kB | 0.14 s |
  | 250 in one function | 42 kB | 193 kB | 0.48 s |
  | 500 in one function | 84 kB | 368 kB | 3.8 s |
  | 500 in four functions, with the same output | 84 kB | 371 kB | 0.46 s |

  At 500 loops Clang takes 3.7 s, and 0.5 s without its pass
  `ConstraintEliminationPass`, which removes conditions that follow from
  earlier ones. The machine code of these programs is the same without it;
  of 127 other programs (the run-time benchmarks and tests) only the
  benchmark `maps` changes, by one branch. The pass stays on all the same:
  only an internal option of Clang turns it off, and a function of this
  length is rare and can be split (#985).

  Build time also grows faster than the source for loops over no slice.
  `fn f(n: i64) -> i64` adds up `k` in many loops `for k in 0..n { s += k }`,
  and `main` prints `f(3)`, or the sum of the four functions' results,
  measured the same way:

  | Loops | Source | Build |
  | --- | --- | --- |
  | 125 in one function | 5 kB | 0.21 s |
  | 250 in one function | 10 kB | 0.69 s |
  | 500 in one function | 21 kB | 4.5 s |
  | 125 in each of four functions | 21 kB | 0.72 s |

  With `0..10` in place of `0..n`, 500 loops take 2.2 s in one function and
  0.59 s in four. There the time is not in `ConstraintEliminationPass` but
  mostly in the passes that unroll loops, remove repeated values and thread
  jumps (#1018).

  Four more shapes, measured the same way (2026-12-31, at d3792e4a, #1291):

  1. `fn work(a: f64x8, k: f64x8) -> f64x8` begins with `var x: f64x8 = a`,
     repeats `x = select(x < k, x * k, x + k)` and returns `x`. `main` passes
     `filled(1.5)` and `filled(1.25)` and prints one lane.
  2. `fn h0(k: i64) -> i64` returns `k`, `h1` returns `h0(k) + h0(k + 1)`,
     `h2` returns `h1(k) + h1(k + 1)`, and so on. The table counts `h1` to
     the last one, and `main` prints `h3(1)`.
  3. `fn work(ps: mut soa []P)`, where `P` has the `f32` fields `x` and `y`,
     repeats the loop `for i in 0..ps.len { ps[i].x += ps[i].y }`. `main`
     passes a `soa [8]P` of zeros.
  4. `fn work(xs: mut []i32)` repeats a loop `for i in 0..xs.len / 8` that
     has the statements `let v: i32x8 = load8(xs, i * 8)` and
     `store8(mut xs, i * 8, v + one)`, where `one` is `filled(1)`. `main`
     passes a `[16]i32` of zeros.

  | Shape | Build | Slowest pass of Clang, and its share |
  | --- | --- | --- |
  | 1, until #1339 | 125 statements: 0.35 s, 250: 1.4 s, 500: 4.3 s | `SROAPass`, 5.9 of 6.8 s |
  | 1 with `f64x4`, until #1339 | 500: 1.2 s, 1,000: 4.3 s | not looked at |
  | 1 with `f32x8` | 500: 0.24 s | not looked at |
  | 2, at d3792e4a | 1,000 functions: 0.74 s, 2,000: 2.1 s, 4,000: 6.4 s | `IPSCCPPass`, 5.6 of 11.0 s |
  | 3 | 125 loops: 0.29 s, 250: 0.82 s, 500: 4.8 s | `ConstraintEliminationPass`, 3.6 of 5.3 s |
  | 4 | 125 loops: 0.26 s, 250: 0.84 s, 500: 5.2 s | `ConstraintEliminationPass`, 3.6 of 5.5 s |

  The builds are processor time. The shares are elapsed time, of the largest
  size, from one run of Clang with `-ftime-report` while the other three
  files were compiled too; compare them only with each other.
  Since #1339, the C for `select` on lanes of `f64` chooses two values at a
  time, with the two 32-bit lanes of the mask made wider first. Shape 1 takes
  0.27 s, 0.41 s, 0.90 s and about 2.3 s for 125, 250, 500 and 1,000
  statements (median of three on a busy machine; the last varied from 1.5 to
  2.4 s). With `f64x4`, 500 take 0.32 s and 1,000 take 0.64 s; with `f32x8`,
  which did not change, 0.27 s and 0.49 s. In pairs, GCC compiled comparisons
  of `f64` lanes faster but the program ran slower, so they still write lane
  by lane.
  Since #1357, the C declares the stack counter `chd_used` as an array of
  one element: `IPSCCPPass` tracks scalars through long chains of calls and
  skips arrays. For shape 2, the median user time of three builds fell from
  0.77 to 0.54 s for 1,000 functions, from 2.11 to 1.08 s for 2,000 and from
  7.83 to 2.06 s for 4,000. The machine code of 18 workloads (not `calls` and
  `calls_rare`) and of the first two chains is the same with Clang and GCC.
  With the 500 loops of shape 4 in four functions, 125 in each, which `main`
  calls in turn with the same array, the build takes 0.88 s.
- **Many instances of generic functions.** The ceiling of 12.6 on time and
  memory leaves out the C compiler. In this program `f0` returns 1, each of
  `f1` to `f13` adds the results of two calls of the function before it, with
  an array of one and an array of two copies of its argument, and `main`
  prints `f13(1)`. Its 1 kB of source becomes 21 MB of C. `check` takes 0.06 s,
  the build 49 s of processor time (one run, with the same machine, Clang and
  options), and its largest process has a maximum resident set of 0.7 GB. Up
  to `f12` the build takes 9.7 s, up to `f11` 2.8 s. `check` still accepts
  `f14`, and `f15` exceeds a limit of 24.6 (E9001) (#1018).
