# Parallel Execution Benchmarks

Workloads and runner for points 8 and 13 of
[`docs/design/parallel-performance.md`](../../docs/design/parallel-performance.md).

## Workloads (`src/`)

Each workload comes as a Chidoli `parallel` program, a Chidoli program with
ordinary loops in place of `parallel` (criterion 2), and a checked C11/pthreads
program sharing `src/parallel_common.h` with the same parts, bounds/overflow/stack-budget
checks, and atomic work counter:

1. **Flock** (`flock.chi`, `flock_loop.chi`, `flock_checked.c`, and the original
   unchecked `flock.c`): 100,000 birds on a 128×128 spatial grid, rebuilt
   sequentially each frame, followed by two `parallel` passes (`steer_part` and
   `move_part`) over parts of 1,024 birds.
2. **Picture** (`picture.chi`, `picture_loop.chi`, `picture_checked.c`): a
   1024×1024 image divided into 16-row parts; each pixel runs a fixed-parameter
   64-iteration escape-time shader with smooth shading (same work per frame,
   frame index mixed into the hash).
3. **Triad** (`triad.chi`, `triad_loop.chi`, `triad_checked.c`):
   `a[i] = b[i] + k * c[i]` over three `f64` arrays of 16,777,216 elements
   (384 MiB total, > 4× last-level cache), reporting memory bandwidth in GB/s
   and speed-up.
4. **Empty statement** (`empty.chi`, `empty_checked.c`, `bench_sleep.c`):
   criterion 5 latency of a `parallel` statement with one part per thread whose
   function only returns, both back-to-back and after 2 ms without work (both
   sides sleep via `nanosleep` in `bench_sleep.c`, linked with `--link`).

## Running

```sh
go run ./bench/parallel                       # full suite (5 rounds) and point 13 criteria
go run ./bench/parallel -small                # small sizes for CI (1, 2, 3, 4, 8T; no time judging)
go run ./bench/parallel -json parallel.json   # also write metadata and every frame time
go test ./bench/parallel                      # interp, loop, C, criteria, check stops, TSan
```

In a full run, each workload runs for five rounds (alternating whether C or
Chidoli runs first in every second round), with 1,000 frames at 4 threads for
the flock and picture (criterion 6). Criteria 2 to 6 are judged only when all
sizes, frame counts, seed, `-spin`, and `-rounds` are at their defaults, and
count only on the reference machine (D26).

One run of this command gives one of the five ratios of D19
([`docs/decisions.md`](../../docs/decisions.md)). Accepting a version takes five
separate runs, and each limit holds for their median, not rounded. The criteria
are those of D40, so the further conditions of D19 (1.035, the spread of the
runs) do not apply to them.

Flags: `-small` small CI sizes without judging times, `-rounds` (default `5`),
`-birds`, `-flock-part`, `-frames`, `-width`, `-height`, `-part-rows`,
`-picture-frames`, `-triad-count`, `-triad-part`, `-triad-frames`, `-spin`
(`1` or `0`, C baselines only), `-empty`, `-idle`, `-seed`, `-json`.

Exit statuses (of the built binary; `go run` turns every non-zero status into `1`):
`0` all judged criteria met and all results equal bit for bit, `1` result mismatch
or a judged criterion `fail` or `incomplete` (still writes `-json` if set), `2`
usage, unknown core count on a full run, or build/run/write error.

## Further measurements (`-measure`)

Point 13 of [`docs/design/parallel-performance.md`](../../docs/design/parallel-performance.md)
calls for three further measurements on the flock (`chidoli_parallel` and
`c_checked`), alternating which side runs first for each thread count. By
default they run with `1`, `4`, and all physical cores (up to 64, sorted without
repeats); `-threads` (for example `-threads 1,4`) chooses other counts, `-sides`
(`c`, `chidoli`, `c,chidoli` or `chidoli,c`) which sides are measured and in which order
(the 200 frames before a long run are always done by both),
`-small` runs short sizes for CI, and `-json` writes metadata, every frame time,
and every sample. Times are not judged because limits have not been set yet; all
results (hash and sum) of the same number of frames must match bit for bit
across both sides and all thread counts (status `1` on mismatch). The fixed
number of frames whose state must be equal for every number of threads is that
of `delays` (10,000 frames) and the calibration of `long` (200 frames), each for
the counts of one command. The long runs of different counts have different
numbers of frames, so their results are not compared with each other, nor are
the two sides if they run in separate commands.

With one count, C runs first and the program after it, on a machine that is
warm by then; run the command again with `-sides chidoli,c` for the other order.
The report names the time at which each run started. An error keeps what was
measured before it: the report and the JSON say that they are incomplete, and
the status is `2`.

```sh
go run ./bench/parallel -measure delays               # ~16 min: 10,000 frames per side and thread count
go run ./bench/parallel -measure load                 # ~5 min: 1,000 frames alone and beside memory_load
go run ./bench/parallel -measure long -threads 4      # ~80 min: about 40 min per side and thread count
```

- **Rare delays (`-measure delays`):** ~16 minutes at default sizes (10,000
  frames). Reports median, 99th percentile, 99.9th percentile (element
  `ceil(0.999 * n)`, the 9,990th of 10,000), and maximum frame time with its
  1-based frame number (first on tie).
- **Flock beside a load on memory (`-measure load`):** ~5 minutes at default
  sizes (1,000 frames alone and 1,000 frames beside `src/memory_load.c`, which
  continuously reads and writes two 256 MiB arrays). Reports median, 99%,
  99.9%, and maximum of both runs, the ratio of the medians, and the memory
  bandwidth moved by the load in GB/s.
- **Long run (`-measure long`, `-minutes`, default `30`):** about 40 minutes for
  each side and each thread count. Calibrates
  with 200 frames on each side, chooses one shared frame count from the smaller
  median (`minutes * 60 s / median * 1.25`, rounded up, since a calibration may be
  slower than the run), and samples reserved
  and resident memory (with `src/memory_sample.c`, since a sandbox may refuse `ps`) and processor clock
  (`/sys/devices/system/cpu/cpu*/cpufreq/scaling_cur_freq`, where available)
  every 10 seconds, counting any failed samples. Reports for each complete
  minute the frame count, median, 99.9th percentile, maximum with its frame
  number, maximum reserved and resident memory (the resident memory is never
  judged) and the highest
  clock of a processor, plus any
  trailing incomplete rest. Exits with status `1` if fewer complete minutes than
  requested elapsed, if reserved memory grew after the first minute (before the
  sum of frame times passed), or if fewer than two such samples were taken.
  Each sample starts a program, which can slow a frame: with a few thousand frames in
  a minute, six samples can set its 99.9th percentile and maximum. So compare
  the two sides, which are sampled alike, and take rare delays from `delays`,
  which has no samples.
