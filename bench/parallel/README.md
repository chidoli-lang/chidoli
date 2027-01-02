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

## Not yet measured by this command

Point 13 of [`docs/design/parallel-performance.md`](../../docs/design/parallel-performance.md)
also calls for three measurements that this command does not perform yet:

- **Rare delays:** the 99.9th percentile (the 9,990th of 10,000 frame times in
  order) and the maximum frame time with its frame number.
- **Flock beside a load on memory:** running the flock while another process
  continuously reads and writes large arrays.
- **30-minute long run:** median, 99.9th percentile, and maximum of each minute,
  reserved and resident memory of the process (verifying no memory growth from
  frame to frame after the first minute), processor clock where reported, and
  state equality across thread counts after a fixed number of frames.
